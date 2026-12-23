package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

func (c *client) pickStore(ctx context.Context, input io.Reader, output io.Writer) (string, error) {
	reader := bufio.NewScanner(input)
	for page := 1; ; page++ {
		var result storePage
		if err := c.request(ctx, fmt.Sprintf("%s?page=%d", strings.TrimSuffix(base, "/"), page), nil, &result); err != nil {
			return "", err
		}
		if len(result.Data) == 0 {
			return "", errors.New("no accessible stores")
		}
		for i, store := range result.Data {
			if !uuidRE.MatchString(store.ID) {
				return "", errors.New("invalid store identifier")
			}
			fmt.Fprintf(output, "%d. %q (%s)\n", i+1, store.Domain, store.ID)
		}
		label := "Select a store by number or handle"
		if result.More {
			label += " or n for next page"
		}
		var number int
		choice, err := prompt(ctx, reader, output, label, func(value string) error {
			if value == "n" && result.More {
				return nil
			}
			n, err := strconv.Atoi(strings.TrimPrefix(value, "#"))
			for i, store := range result.Data {
				if shopHandle(value) == shopHandle(store.Domain) {
					if err == nil && n >= 1 && n <= len(result.Data) && n != i+1 {
						return errors.New("ambiguous store, use #number for a row or the full shop domain")
					}
					number = i + 1
					return nil
				}
			}
			if err != nil || n < 1 || n > len(result.Data) {
				return errors.New("choose one of the listed stores")
			}
			number = n
			return nil
		})
		if err != nil {
			return "", err
		}
		if choice == "n" {
			continue
		}
		return strings.ToLower(result.Data[number-1].ID), nil
	}
}

type storePage struct {
	Data []struct {
		ID     string `json:"id"`
		Domain string `json:"shop_domain"`
	} `json:"data"`
	More bool `json:"has_more"`
}

var handleRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func shopHandle(value string) string {
	return strings.TrimSuffix(strings.ToLower(value), ".myshopify.com")
}

func (c *client) verifyStore(ctx context.Context, token string) error {
	for page := 1; page <= 100; page++ {
		var result storePage
		if err := c.requestWithToken(ctx, token, fmt.Sprintf("/api/v1/stores?page=%d", page), nil, &result); err != nil {
			return fmt.Errorf("verify store access: %w", err)
		}
		for _, store := range result.Data {
			if shopHandle(store.Domain) == c.loginStore {
				return nil
			}
		}
		if !result.More || len(result.Data) == 0 {
			break
		}
	}
	return fmt.Errorf("store %s was not authorized, run layers login --store %s and select it in the browser", c.loginStore, c.loginStore)
}
