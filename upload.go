package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
)

type uploadForm struct {
	ID     string            `json:"upload_id"`
	URL    string            `json:"url"`
	Fields map[string]string `json:"fields"`
}

// Keep the bundle out of API requests and the bearer token out of S3.
func (c *client) upload(ctx context.Context, path, store, function string, b bundle) (string, error) {
	data, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	if len(data) > 512<<10 {
		return "", errors.New("upload exceeds 512 KiB")
	}
	digest := sha256.Sum256(data)
	meta := map[string]any{"bytes": len(data), "sha256": fmt.Sprintf("%x", digest)}
	var form uploadForm
	if err := c.request(ctx, path+"/uploads", meta, &form); err != nil {
		return "", err
	}
	u, err := url.Parse(form.URL)
	if err != nil || u.User != nil || u.Host == "" || !uuidRE.MatchString(form.ID) || form.Fields["key"] != "tmp/function-uploads/"+store+"/"+function+"/"+form.ID+".json" ||
		form.Fields["x-amz-checksum-sha256"] != base64.StdEncoding.EncodeToString(digest[:]) ||
		!(u.Scheme == "https" || (u.Scheme == "http" && u.Hostname() == "127.0.0.1" && strings.HasPrefix(c.origin, "http://127.0.0.1:"))) {
		return "", errors.New("invalid upload destination")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for k, v := range form.Fields {
		if err := writer.WriteField(k, v); err != nil {
			return "", err
		}
	}
	// S3 requires the file to be the final field.
	file, err := writer.CreateFormFile("file", "bundle.json")
	if err != nil {
		return "", err
	}
	if _, err = file.Write(data); err != nil {
		return "", err
	}
	if err = writer.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, form.URL, &body)
	if err != nil {
		return "", errors.New("invalid upload URL")
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return "", errors.New("bundle upload failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("bundle upload failed (HTTP %d)", resp.StatusCode)
	}
	return form.ID, nil
}
