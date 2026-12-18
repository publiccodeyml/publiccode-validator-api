package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	publiccodeParser "github.com/publiccodeyml/libpubliccode/v5"
	"github.com/publiccodeyml/publiccode-validator-api/v2/internal/common"
	"github.com/stretchr/testify/require"
)

func TestTransientExternalCheckErrors(t *testing.T) {
	stalled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rate-limited":
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/stalled":
			<-stalled
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		case "/bad-gateway":
			w.WriteHeader(http.StatusBadGateway)
		case "/down":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/gateway-timeout":
			w.WriteHeader(http.StatusGatewayTimeout)
		case "/broken":
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	defer close(stalled)

	handler := NewPubliccodeymlValidatorHandler("dev")
	parser, err := publiccodeParser.NewParser(publiccodeParser.ParserConfig{
		BaseURL: server.URL, AllowNetworkToPrivateHosts: true, Timeout: 100 * time.Millisecond,
	})
	require.NoError(t, err)
	handler.parserExternalChecks = parser

	app := fiber.New(fiber.Config{ErrorHandler: common.CustomErrorHandler})
	app.Post("/validate", handler.Query)

	valid, err := os.ReadFile("../../testdata/valid.publiccode.yml")
	require.NoError(t, err)
	file := strings.Replace(string(valid), "https://github.com/example/project.git", server.URL+"/project.git", 1)

	for _, tc := range []struct {
		name     string
		urls     string
		status   int
		failures []string
	}{
		{"reachable", "landingURL: /ok\n", http.StatusOK, nil},
		{"rate limited", "landingURL: /rate-limited\n", http.StatusServiceUnavailable, []string{"landingURL"}},
		{"timed out", "roadmap: /stalled\n", http.StatusServiceUnavailable, []string{"roadmap"}},
		{"rate limited and timed out", "landingURL: /rate-limited\nroadmap: /stalled\n", http.StatusServiceUnavailable, []string{"landingURL", "roadmap"}},
		{"bad gateway", "landingURL: /bad-gateway\n", http.StatusServiceUnavailable, []string{"landingURL"}},
		{"server unavailable", "landingURL: /down\n", http.StatusServiceUnavailable, []string{"landingURL"}},
		{"gateway timeout", "roadmap: /gateway-timeout\n", http.StatusServiceUnavailable, []string{"roadmap"}},
		{"server error", "landingURL: /broken\n", http.StatusOK, []string{"landingURL"}},
		{"server unavailable and missing", "landingURL: /down\nroadmap: /missing\n", http.StatusOK, []string{"landingURL", "roadmap"}},
		{"rate limited and missing", "landingURL: /rate-limited\nroadmap: /missing\n", http.StatusOK, []string{"landingURL", "roadmap"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := file + strings.ReplaceAll(tc.urls, ": /", ": "+server.URL+"/")
			req := httptest.NewRequest(http.MethodPost, "/validate?external-checks=true", strings.NewReader(body))
			res, err := app.Test(req, fiber.TestConfig{Timeout: 0})
			require.NoError(t, err)
			defer res.Body.Close()
			data, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			require.Equal(t, tc.status, res.StatusCode, string(data))

			var got struct {
				Valid   *bool `json:"valid"`
				Status  int   `json:"status"`
				Results []struct {
					Key string `json:"key"`
				} `json:"results"`
			}
			require.NoError(t, json.Unmarshal(data, &got))
			keys := []string{}
			for _, res := range got.Results {
				keys = append(keys, res.Key)
			}
			require.ElementsMatch(t, tc.failures, keys)

			if tc.status == http.StatusServiceUnavailable {
				require.Equal(t, "application/problem+json", res.Header.Get("Content-Type"))
				require.Equal(t, "60", res.Header.Get("Retry-After"))
				require.Equal(t, http.StatusServiceUnavailable, got.Status)
				require.Nil(t, got.Valid)
			} else {
				require.Equal(t, tc.failures == nil, *got.Valid)
			}
		})
	}
}
