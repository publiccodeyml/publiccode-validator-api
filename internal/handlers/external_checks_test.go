package handlers

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gofiber/fiber/v3"
	publiccodeParser "github.com/publiccodeyml/libpubliccode/v5"
	"github.com/publiccodeyml/publiccode-validator-api/v2/internal/common"
	"github.com/stretchr/testify/require"
)

func TestExternalCheckLimit(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	handler := NewPubliccodeymlValidatorHandler("dev")
	parser, err := publiccodeParser.NewParser(publiccodeParser.ParserConfig{
		BaseURL: server.URL, AllowNetworkToPrivateHosts: true,
	})
	require.NoError(t, err)
	handler.parserExternalChecks = parser
	app := fiber.New(fiber.Config{ErrorHandler: common.CustomErrorHandler})
	app.Add([]string{"POST", "QUERY"}, "/validate", handler.Query)
	for _, method := range []string{"POST", "QUERY"} {
		for _, tc := range []struct {
			count    int
			distinct int
			external bool
			status   int
			fetches  int64
		}{
			{50, 50, true, 200, 50}, {51, 51, true, 422, 0}, {51, 51, false, 200, 0}, {100, 1, true, 200, 1},
		} {
			t.Run(fmt.Sprintf("%s/%d/%d/%t", method, tc.count, tc.distinct, tc.external), func(t *testing.T) {
				requests.Store(0)
				// A missing required URL must not bypass admission for other fields.
				body := "publiccodeYmlVersion: '0.5'\ndescription:\n  en:\n    screenshots:\n"
				for i := range tc.count {
					body += fmt.Sprintf("      - image%d.png\n", i%tc.distinct)
				}
				req := httptest.NewRequest(method, fmt.Sprintf("/validate?external-checks=%t", tc.external), strings.NewReader(body))
				res, err := app.Test(req, fiber.TestConfig{Timeout: 0})
				require.NoError(t, err)
				defer res.Body.Close()
				require.Equal(t, tc.status, res.StatusCode)
				require.Equal(t, tc.fetches, requests.Load())
				if tc.status == 422 {
					require.Equal(t, "application/problem+json", res.Header.Get("Content-Type"))
					data, err := io.ReadAll(res.Body)
					require.NoError(t, err)
					require.JSONEq(t, `{"title":"too many external check URLs","detail":"external checks allow at most 50 distinct URLs per document","status":422}`, string(data))
				}
			})
		}
	}
}

func TestExternalCheckURLs(t *testing.T) {
	u := &publiccodeParser.URL{Scheme: "https", Host: "example.com"}
	path := "logo.png"
	pc := &publiccodeParser.PublicCodeV0{
		URL: u, LandingURL: u, Roadmap: u, Logo: &path, MonochromeLogo: &path,
		Description: map[string]publiccodeParser.DescV0{
			"en": {Documentation: u, APIDocumentation: u, Screenshots: []string{"image.png", "image.png"}},
			"de": {Documentation: u, APIDocumentation: u, Screenshots: []string{"image.png"}},
		},
	}
	pc.Legal.AuthorsFile = &path
	require.Equal(t, 3, externalCheckURLs(*pc))
}
