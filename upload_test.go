package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUploadValidation(t *testing.T) {
	valid := loadTestdata(t, "valid.publiccode.yml")
	invalid := loadTestdata(t, "invalid.publiccode.yml")
	for _, method := range []string{http.MethodPost, "QUERY"} {
		for _, tc := range []struct {
			name       string
			fields     []string
			contents   []string
			truncate   bool
			compressed bool
			status     int
			valid      bool
		}{
			{name: "valid", fields: []string{"file"}, contents: []string{valid}, status: 200, valid: true},
			{name: "invalid YAML", fields: []string{"file"}, contents: []string{invalid}, status: 200},
			{name: "compressed", fields: []string{"file"}, contents: []string{valid}, compressed: true, status: 200, valid: true},
			{name: "missing", status: 400},
			{name: "wrong field", fields: []string{"document"}, contents: []string{valid}, status: 400},
			{name: "empty", fields: []string{"file"}, contents: []string{""}, status: 400},
			{name: "multiple", fields: []string{"file", "file"}, contents: []string{valid, valid}, status: 400},
			{name: "extra field", fields: []string{"file", "extra"}, contents: []string{valid, "value"}, status: 400},
			{name: "truncated", fields: []string{"file"}, contents: []string{valid}, truncate: true, status: 400},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				var body bytes.Buffer
				form := multipart.NewWriter(&body)
				for i, field := range tc.fields {
					part, err := form.CreateFormFile(field, "publiccode.yml")
					require.NoError(t, err)
					_, err = io.WriteString(part, tc.contents[i])
					require.NoError(t, err)
				}
				require.NoError(t, form.Close())
				data := body.Bytes()
				if tc.truncate {
					data = data[:len(data)-20]
				}
				if tc.compressed {
					var encoded bytes.Buffer
					writer := gzip.NewWriter(&encoded)
					_, err := writer.Write(data)
					require.NoError(t, err)
					require.NoError(t, writer.Close())
					data = encoded.Bytes()
				}
				req := httptest.NewRequest(method, "/v1/validate", bytes.NewReader(data))
				req.Header.Set("Content-Type", form.FormDataContentType())
				if tc.compressed {
					req.Header.Set("Content-Encoding", "gzip")
				}
				res, err := app.Test(req)
				require.NoError(t, err)
				defer res.Body.Close()
				response, err := io.ReadAll(res.Body)
				require.NoError(t, err)
				t.Logf("HTTP %d: %s", res.StatusCode, response)
				assert.Equal(t, tc.status, res.StatusCode, string(response))
				if tc.status == 200 {
					assert.Contains(t, string(response), `"valid":`+map[bool]string{true: "true", false: "false"}[tc.valid])
				} else {
					assert.Equal(t, "application/problem+json", res.Header.Get("Content-Type"))
				}
			})
		}
	}
}

func TestUploadBodyLimit(t *testing.T) {
	server := setup(fiber.Config{BodyLimit: 1024})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- server.Listener(listener, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { require.NoError(t, server.Shutdown()); require.NoError(t, <-done) })
	for _, compressed := range []bool{false, true} {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("file", "publiccode.yml")
		require.NoError(t, err)
		_, err = part.Write(bytes.Repeat([]byte("x"), 2048))
		require.NoError(t, err)
		require.NoError(t, form.Close())
		data := body.Bytes()
		if compressed {
			var encoded bytes.Buffer
			writer := gzip.NewWriter(&encoded)
			_, err = writer.Write(data)
			require.NoError(t, err)
			require.NoError(t, writer.Close())
			data = encoded.Bytes()
		}
		req, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/v1/validate", bytes.NewReader(data))
		require.NoError(t, err)
		req.Header.Set("Content-Type", form.FormDataContentType())
		if compressed {
			req.Header.Set("Content-Encoding", "gzip")
		}
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		assert.Equal(t, http.StatusRequestEntityTooLarge, res.StatusCode)
	}
}
