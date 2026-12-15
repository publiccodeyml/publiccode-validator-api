package handlers

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	publiccodeParser "github.com/publiccodeyml/libpubliccode/v5"
	"github.com/publiccodeyml/publiccode-validator-api/v2/internal/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseBudget(t *testing.T) {
	file, err := os.ReadFile("../../testdata/valid.publiccode.yml")
	require.NoError(t, err)

	for _, tc := range []struct {
		name   string
		free   int64
		status int
	}{
		{"fits", int64(len(file)), http.StatusOK},
		{"exhausted", int64(len(file)) - 1, http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := NewPubliccodeymlValidatorHandler("dev")
			handler.budget.wait = 50 * time.Millisecond
			require.True(t, handler.budget.sem.TryAcquire(parseBudgetBytes-tc.free))

			app := fiber.New(fiber.Config{ErrorHandler: common.CustomErrorHandler})
			app.Post("/validate", handler.Query)

			req := httptest.NewRequest(http.MethodPost, "/validate", bytes.NewReader(file))
			res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
			require.NoError(t, err)
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			require.NoError(t, err)

			assert.Equal(t, tc.status, res.StatusCode, string(body))
			if tc.status == http.StatusServiceUnavailable {
				assert.Equal(t, "5", res.Header.Get(fiber.HeaderRetryAfter))
				assert.JSONEq(t, `{"title":"server busy","detail":"too many large validations in progress, try again later","status":503}`, string(body))
			}

			handler.budget.sem.Release(parseBudgetBytes - tc.free)
			assert.True(t, handler.budget.sem.TryAcquire(parseBudgetBytes), "budget not released")
		})
	}
}

func TestExternalChecksBudget(t *testing.T) {
	// The relative screenshot path resolves against the test server.
	file := []byte("publiccodeYmlVersion: '0.5'\ndescription:\n  en:\n    screenshots:\n      - image.png\n")
	handler := NewPubliccodeymlValidatorHandler("dev")

	// Network checks run without holding the budget of the other validations.
	var checks, heldBudget atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		checks.Add(1)
		if handler.budget.sem.TryAcquire(parseBudgetBytes) {
			handler.budget.sem.Release(parseBudgetBytes)
		} else {
			heldBudget.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	parser, err := publiccodeParser.NewParser(publiccodeParser.ParserConfig{
		BaseURL: server.URL, AllowNetworkToPrivateHosts: true,
	})
	require.NoError(t, err)
	handler.parserExternalChecks = parser
	handler.externalBudget.wait = 50 * time.Millisecond

	app := fiber.New(fiber.Config{ErrorHandler: common.CustomErrorHandler})
	app.Post("/validate", handler.Query)

	for _, tc := range []struct {
		name   string
		query  string
		body   []byte
		status int
	}{
		{"with external checks", "?external-checks=true", file, http.StatusOK},
		// Slow external checks hold the whole external checks budget from here.
		{"without external checks", "", file, http.StatusOK},
		{"with external checks busy", "?external-checks=true", file, http.StatusServiceUnavailable},
		{
			"over the external checks body limit", "?external-checks=true",
			append(file, bytes.Repeat([]byte("#"), externalChecksBodyLimit)...),
			http.StatusRequestEntityTooLarge,
		},
	} {
		if tc.name == "without external checks" {
			require.Positive(t, checks.Load())
			require.Zero(t, heldBudget.Load(), "network checks held the parse budget")
			require.True(t, handler.externalBudget.sem.TryAcquire(externalChecksBudgetBytes))
		}

		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/validate"+tc.query, bytes.NewReader(tc.body))
			res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
			require.NoError(t, err)
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			require.NoError(t, err)

			assert.Equal(t, tc.status, res.StatusCode, string(body))
		})
	}

	assert.True(t, handler.budget.sem.TryAcquire(parseBudgetBytes), "parse budget not released")
}
