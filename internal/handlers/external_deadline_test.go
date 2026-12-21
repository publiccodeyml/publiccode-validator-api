package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	publiccodeParser "github.com/publiccodeyml/libpubliccode/v5"
	"github.com/publiccodeyml/publiccode-validator-api/v2/internal/common"
	"github.com/stretchr/testify/require"
)

func TestExternalChecksDeadline(t *testing.T) {
	valid, err := os.ReadFile("../../testdata/valid.publiccode.yml")
	require.NoError(t, err)

	for _, method := range []string{http.MethodPost, "QUERY"} {
		for _, scenario := range []string{"total limit", "parent deadline", "parent cancellation", "retry wait"} {
			t.Run(method+"/"+scenario, func(t *testing.T) {
				// The parent also bounds a broken implementation during the test.
				requestCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()

				stopped := make(chan struct{}, 1)
				release := make(chan struct{})
				var checks atomic.Int64
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if !strings.HasPrefix(r.URL.Path, "/slow") {
						return
					}
					checks.Add(1)
					if scenario == "parent cancellation" {
						cancel()
					}
					if scenario == "retry wait" {
						w.Header().Set("Retry-After", "60")
						w.WriteHeader(http.StatusTooManyRequests)
						return
					}
					select {
					case <-r.Context().Done():
						stopped <- struct{}{}
					case <-release:
					}
				}))
				defer server.Close()
				defer close(release)

				handler := NewPubliccodeymlValidatorHandler("dev")
				require.Equal(t, 30*time.Second, handler.externalTimeout)
				handler.externalTimeout = 100 * time.Millisecond
				if strings.HasPrefix(scenario, "parent ") {
					handler.externalTimeout = 5 * time.Second
				}
				parser, err := publiccodeParser.NewParser(publiccodeParser.ParserConfig{
					BaseURL: server.URL, AllowNetworkToPrivateHosts: true,
				})
				require.NoError(t, err)
				handler.parserExternalChecks = parser

				app := fiber.New(fiber.Config{ErrorHandler: common.CustomErrorHandler})
				app.Use(func(ctx fiber.Ctx) error {
					ctx.SetContext(requestCtx)
					if scenario == "parent deadline" {
						deadlineCtx, stop := context.WithTimeout(requestCtx, 50*time.Millisecond)
						defer stop()
						ctx.SetContext(deadlineCtx)
					}
					return ctx.Next()
				})
				app.Add([]string{http.MethodPost, "QUERY"}, "/validate", handler.Query)

				file := strings.ReplaceAll(string(valid), "https://github.com/example/project.git", server.URL+"/project.git")
				file += "landingURL: " + server.URL + "/slow1\nroadmap: " + server.URL + "/slow2\n"
				start := time.Now()
				req := httptest.NewRequest(method, "/validate?external-checks=true", strings.NewReader(file))
				res, err := app.Test(req, fiber.TestConfig{Timeout: 3 * time.Second})
				require.NoError(t, err)
				defer res.Body.Close()
				body, err := io.ReadAll(res.Body)
				require.NoError(t, err)
				require.Less(t, time.Since(start), time.Second)
				require.Equal(t, http.StatusServiceUnavailable, res.StatusCode, string(body))
				require.Equal(t, "application/problem+json", res.Header.Get("Content-Type"))
				require.Equal(t, "60", res.Header.Get("Retry-After"))
				require.JSONEq(t, `{"title":"external checks unavailable","detail":"external checks did not finish in time, try again later","status":503}`, string(body))
				require.EqualValues(t, 1, checks.Load(), "checks continued after the deadline")
				if scenario != "retry wait" {
					select {
					case <-stopped:
					case <-time.After(time.Second):
						t.Fatal("external request was not canceled")
					}
				}

				require.True(t, handler.budget.sem.TryAcquire(parseBudgetBytes), "parse budget not released")
				handler.budget.sem.Release(parseBudgetBytes)
				require.True(t, handler.externalBudget.sem.TryAcquire(externalChecksBudgetBytes), "external budget not released")
				handler.externalBudget.sem.Release(externalChecksBudgetBytes)

				requestCtx = t.Context()
				req = httptest.NewRequest(method, "/validate?external-checks=true", strings.NewReader(strings.ReplaceAll(file, "/slow", "/ok")))
				res, err = app.Test(req, fiber.TestConfig{Timeout: 3 * time.Second})
				require.NoError(t, err)
				defer res.Body.Close()
				require.Equal(t, http.StatusOK, res.StatusCode)
			})
		}
	}
}
