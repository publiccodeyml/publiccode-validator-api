package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	publiccodeParser "github.com/publiccodeyml/libpubliccode/v5"
	"github.com/stretchr/testify/require"
)

func TestExternalChecksUserAgent(t *testing.T) {
	agents := make(chan string, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agents <- r.UserAgent()
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	handler := NewPubliccodeymlValidatorHandler("1.2.3")
	config := externalChecksConfig("1.2.3")
	config.BaseURL = server.URL
	config.AllowNetworkToPrivateHosts = true
	parser, err := publiccodeParser.NewParser(config)
	require.NoError(t, err)
	handler.parserExternalChecks = parser
	app := fiber.New()
	app.Post("/validate", handler.Query)

	body := "publiccodeYmlVersion: '0.5'\nlogo: logo.png\n"
	req := httptest.NewRequest(http.MethodPost, "/validate?external-checks=true", strings.NewReader(body))
	res, err := app.Test(req, fiber.TestConfig{Timeout: 0})
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t,
		"publiccode-validator-api/1.2.3 (+https://github.com/publiccodeyml/publiccode-validator-api) "+
			publiccodeParser.UserAgent(),
		<-agents,
	)
}
