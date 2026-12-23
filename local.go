package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

type checkResult struct {
	Code   string `json:"code"`
	Passed bool   `json:"passed"`
	Error  string `json:"error,omitempty"`
}

func (o *options) checkAll(ctx context.Context) error {
	ps := discover()
	if len(ps) == 0 {
		return errors.New("no Function manifests found, run from your Layers project root")
	}
	var results []checkResult
	failed := 0
	for _, p := range ps {
		if err := ctx.Err(); err != nil {
			return err
		}
		var b bundle
		err := p.err
		if err == nil {
			b, err = p.build()
		}
		if err == nil {
			err = p.check(b)
		}
		row := checkResult{Code: p.Code, Passed: err == nil}
		if p.err != nil {
			row.Code = p.dir
		}
		if err != nil {
			failed++
			row.Error = err.Error()
		}
		results = append(results, row)
		if o.human() {
			if err != nil {
				fmt.Printf("FAIL %s · %v\n", row.Code, err)
			} else {
				fmt.Println("PASS", p.Code)
			}
		}
	}
	if !o.human() {
		if err := emit(results); err != nil {
			return err
		}
	}
	if failed != 0 {
		return fmt.Errorf("%d of %d Functions failed", failed, len(ps))
	}
	return nil
}

type measurement struct {
	Fixture    string  `json:"fixture"`
	Iterations int     `json:"iterations"`
	Input      int     `json:"input_bytes"`
	Output     int     `json:"output_bytes"`
	P50        float64 `json:"p50_ms"`
	P95        float64 `json:"p95_ms"`
}

func measure(ctx context.Context, b bundle, path string, n int) (measurement, error) {
	m := measurement{Fixture: path, Iterations: n}
	if n < 1 || n > 1000 {
		return m, errors.New("--iterations must be between 1 and 1000")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	m.Input = len(data)
	batch := strings.HasSuffix(path, ".batch.input.json")
	samples := make([]time.Duration, n)
	for i := range samples {
		if err := ctx.Err(); err != nil {
			return m, err
		}
		start := time.Now()
		result, err := b.run(data, batch)
		samples[i] = time.Since(start)
		if err != nil {
			if strings.Contains(path, ".layers/recordings/") {
				return m, errors.New("execution failed on recorded input")
			}
			return m, err
		}
		out, err := json.Marshal(result)
		if err != nil {
			return m, err
		}
		m.Output = max(m.Output, len(out))
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	ms := func(p int) float64 { return float64(samples[(n*p-1)/100]) / float64(time.Millisecond) }
	m.P50, m.P95 = ms(50), ms(95)
	return m, nil
}

func (o *options) benchmark(ctx context.Context, p project, b bundle) error {
	var rows []measurement
	for _, file := range p.fixtures() {
		m, err := measure(ctx, b, file, o.iterations)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		rows = append(rows, m)
	}
	if !o.human() {
		return emit(rows)
	}
	fmt.Printf("Local JavaScript · %d runs per fixture · fresh VM per run\n", o.iterations)
	for _, m := range rows {
		fmt.Printf("%s  p50 %.3f ms  p95 %.3f ms  in %d B  out %d B\n", m.Fixture, m.P50, m.P95, m.Input, m.Output)
	}
	return nil
}
