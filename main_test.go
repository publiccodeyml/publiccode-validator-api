package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	publiccodeParser "github.com/publiccodeyml/libpubliccode/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	app *fiber.App
)

type TestCase struct {
	description string

	// Test input
	query   string
	body    string
	headers map[string][]string

	// Expected output
	expectedCode        int
	expectedBody        string
	expectedContentType string
	expectedHeaders     map[string]string
	validateFunc        func(t *testing.T, response map[string]any)
}

func init() {
	// Setup the app as it is done in the main function
	app = Setup()
}

func TestMain(m *testing.M) {
	code := m.Run()

	os.Exit(code)
}

func loadTestdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("cannot read testdata/%s: %v", name, err)
	}
	return string(b)
}

func runTestCases(t *testing.T, tests []TestCase) {
	for _, test := range tests {
		description := test.description
		if description == "" {
			description = test.query
		}

		t.Run(description, func(t *testing.T) {
			query := strings.Split(test.query, " ")

			u, err := url.Parse(query[1])
			if err != nil {
				assert.Fail(t, err.Error())
			}

			req, err := http.NewRequest(
				query[0],
				query[1],
				strings.NewReader(test.body),
			)
			if err != nil {
				assert.Fail(t, err.Error())
			}

			if test.headers != nil {
				req.Header = test.headers
			}
			req.URL.RawQuery = u.RawQuery

			res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
			assert.Nil(t, err)

			assert.Equal(t, test.expectedCode, res.StatusCode)

			body, err := io.ReadAll(res.Body)

			assert.Nil(t, err)

			if test.validateFunc != nil {
				var bodyMap map[string]any
				err = json.Unmarshal(body, &bodyMap)
				assert.Nil(t, err)

				test.validateFunc(t, bodyMap)
				if t.Failed() {
					log.Printf("\nAPI response:\n%s\n", body)
				}
			} else {
				assert.Equal(t, test.expectedBody, string(body))
			}

			assert.Equal(t, test.expectedContentType, res.Header.Get("Content-Type"))
			for name, expectedValue := range test.expectedHeaders {
				assert.Equal(t, expectedValue, res.Header.Get(name))
			}
		})
	}
}

func TestApi(t *testing.T) {
	tests := []TestCase{
		{
			description: "non existing route",
			query:       "GET /v1/i-dont-exist",

			expectedCode:        404,
			expectedBody:        `{"title":"Not Found","status":404}`,
			expectedContentType: "application/problem+json",
		},
	}

	runTestCases(t, tests)
}

func TestUnhandledErrors(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(fmt.Sprintf("panic=%t", panics), func(t *testing.T) {
			var logs bytes.Buffer
			previousOutput := log.Writer()
			log.SetOutput(&logs)
			t.Cleanup(func() { log.SetOutput(previousOutput) })

			app := Setup()
			app.Get("/error", func(ctx fiber.Ctx) error {
				if panics {
					panic("secret internal state")
				}
				return errors.New("secret internal state")
			})

			res, err := app.Test(httptest.NewRequest(http.MethodGet, "/error", nil))
			if !assert.NoError(t, err) {
				return
			}
			defer res.Body.Close()

			body, err := io.ReadAll(res.Body)
			assert.NoError(t, err)
			assert.Equal(t, http.StatusInternalServerError, res.StatusCode)
			assert.Equal(t, "application/problem+json", res.Header.Get("Content-Type"))
			assert.JSONEq(t, `{"title":"Internal Server Error","status":500}`, string(body))
			assert.Contains(t, logs.String(), "secret internal state")
			if panics {
				assert.Contains(t, logs.String(), "main_test.go")
			}
		})
	}
}

func assertNormalizedDocument(t *testing.T, response map[string]any) {
	t.Helper()

	normalized, ok := response["normalized"].(string)
	require.True(t, ok, "normalized must be a YAML string")
	require.NotEmpty(t, normalized)

	parser, err := publiccodeParser.NewParser(publiccodeParser.ParserConfig{DisableExternalChecks: true})
	require.NoError(t, err)
	parsed, err := parser.ParseStream(strings.NewReader(normalized))
	if err != nil {
		var results publiccodeParser.ValidationResults
		require.ErrorAs(t, err, &results)
		for _, result := range results {
			var validationError publiccodeParser.ValidationError
			assert.False(t, errors.As(result, &validationError), "normalized document must remain valid: %v", result)
		}
	}
	document, ok := parsed.(publiccodeParser.PublicCodeV0)
	require.True(t, ok)

	assert.Equal(t, "Medusa", document.Name)
	require.NotNil(t, document.URL)
	assert.Equal(t, "https://github.com/example/project.git", (*url.URL)(document.URL).String())
	assert.Equal(t, "AGPL-3.0-or-later", document.Legal.License)
	assert.Equal(t, []string{"web"}, document.Platforms)
	description, ok := document.Description["en-GB"]
	require.True(t, ok)
	assert.Equal(t, "A rather short description which is probably useless\n", description.ShortDescription)
	require.NotNil(t, description.Features)
	assert.Equal(t, []string{"Just one feature"}, *description.Features)
}

func assertWarningOnlyResponse(t *testing.T, response map[string]any) {
	t.Helper()

	assert.Equal(t, true, response["valid"])
	results, ok := response["results"].([]any)
	require.True(t, ok)
	require.Len(t, results, 1)
	result, ok := results[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "warning", result["type"])
	assert.Equal(t, "publiccodeYmlVersion", result["key"])
	assertNormalizedDocument(t, response)
}

func TestValidateEndpoint(t *testing.T) {
	validYml := loadTestdata(t, "valid.publiccode.yml")
	invalidYml := loadTestdata(t, "invalid.publiccode.yml")
	malformedYml := loadTestdata(t, "malformed.publiccode.yml")
	oldVersionYml := strings.Replace(validYml, `publiccodeYmlVersion: "0"`, `publiccodeYmlVersion: "0.2"`, 1)
	externalChecksYml := strings.Replace(
		validYml,
		"https://github.com/example/project.git",
		"http://127.0.0.1/repository.git",
		1,
	)

	tests := []TestCase{
		{
			description:         "validate: unsupported method",
			query:               "GET /v1/validate",
			expectedCode:        405,
			expectedBody:        `{"title":"Method Not Allowed","status":405}`,
			expectedContentType: "application/problem+json",
			expectedHeaders: map[string]string{
				"Allow": "POST, QUERY",
			},
		},
		{
			description:         "validate with POST: empty body",
			query:               "POST /v1/validate",
			body:                "",
			expectedCode:        400,
			expectedBody:        `{"title":"empty body","detail":"need a body to validate","status":400}`,
			expectedContentType: "application/problem+json",
		},
		{
			description:         "validate with POST: valid file",
			query:               "POST /v1/validate",
			body:                validYml,
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc: func(t *testing.T, response map[string]any) {
				assert.Equal(t, true, response["valid"])
				results, ok := response["results"].([]any)
				assert.True(t, ok)
				assert.Len(t, results, 0)
				assertNormalizedDocument(t, response)
			},
		},
		{
			description:         "validate with POST: file with only warnings",
			query:               "POST /v1/validate",
			body:                oldVersionYml,
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc:        assertWarningOnlyResponse,
		},
		{
			description:         "validate with POST: invalid file",
			query:               "POST /v1/validate",
			body:                invalidYml,
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc: func(t *testing.T, response map[string]any) {
				assert.Equal(t, false, response["valid"])
				results, ok := response["results"].([]any)
				assert.True(t, ok)
				assert.NotEmpty(t, results)
				assert.Nil(t, response["normalized"])
			},
		},
		{
			description:         "validate with POST: unbalanced license expression",
			query:               "POST /v1/validate",
			body:                "publiccodeYmlVersion: \"0\"\nlegal:\n  license: (\n",
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc: func(t *testing.T, response map[string]any) {
				assert.Equal(t, false, response["valid"])
				assert.Contains(t, fmt.Sprint(response["results"]), "legal.license")
			},
		},
		{
			description:         "validate with POST: unterminated license expression",
			query:               "POST /v1/validate",
			body:                "publiccodeYmlVersion: \"0\"\nlegal:\n  license: \"MIT AND (\"\n",
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc: func(t *testing.T, response map[string]any) {
				assert.Equal(t, false, response["valid"])
				assert.Contains(t, fmt.Sprint(response["results"]), "legal.license")
			},
		},
		{
			description:         "validate: empty body",
			query:               "QUERY /v1/validate",
			body:                "",
			expectedCode:        400,
			expectedBody:        `{"title":"empty body","detail":"need a body to validate","status":400}`,
			expectedContentType: "application/problem+json",
		},
		{
			description:         "validate: valid file",
			query:               "QUERY /v1/validate",
			body:                validYml,
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc: func(t *testing.T, response map[string]any) {
				assert.Equal(t, true, response["valid"])
				results, ok := response["results"].([]any)
				assert.True(t, ok)
				assert.Len(t, results, 0)
				assertNormalizedDocument(t, response)
			},
		},
		{
			description:         "validate: file with only warnings",
			query:               "QUERY /v1/validate",
			body:                oldVersionYml,
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc:        assertWarningOnlyResponse,
		},
		{
			description:         "validate: external checks disabled",
			query:               "QUERY /v1/validate",
			body:                externalChecksYml,
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc: func(t *testing.T, response map[string]any) {
				assert.Equal(t, true, response["valid"])
				assert.Empty(t, response["results"])
			},
		},
		{
			description:         "validate: external checks explicitly disabled",
			query:               "QUERY /v1/validate?external-checks=false",
			body:                externalChecksYml,
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc: func(t *testing.T, response map[string]any) {
				assert.Equal(t, true, response["valid"])
				assert.Empty(t, response["results"])
			},
		},
		{
			description:         "validate: external checks enabled",
			query:               "QUERY /v1/validate?external-checks=true",
			body:                externalChecksYml,
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc: func(t *testing.T, response map[string]any) {
				assert.Equal(t, false, response["valid"])
				results, ok := response["results"].([]any)
				assert.True(t, ok)
				assert.NotEmpty(t, results)
				assert.Contains(t, fmt.Sprint(results), "non-public")
				assert.Nil(t, response["normalized"])
			},
		},
		{
			description:         "validate: repeated external checks flag",
			query:               "QUERY /v1/validate?external-checks=true&external-checks=false",
			body:                validYml,
			expectedCode:        400,
			expectedBody:        `{"title":"invalid external-checks parameter","detail":"external-checks must be given once, as true or false","status":400}`,
			expectedContentType: "application/problem+json",
		},
		{
			description:         "validate: repeated identical external checks flag",
			query:               "QUERY /v1/validate?external-checks=true&external-checks=true",
			body:                validYml,
			expectedCode:        400,
			expectedBody:        `{"title":"invalid external-checks parameter","detail":"external-checks must be given once, as true or false","status":400}`,
			expectedContentType: "application/problem+json",
		},
		{
			description:         "validate: repeated malformed external checks flag",
			query:               "QUERY /v1/validate?external-checks=false&external-checks=bogus",
			body:                validYml,
			expectedCode:        400,
			expectedBody:        `{"title":"invalid external-checks parameter","detail":"external-checks must be given once, as true or false","status":400}`,
			expectedContentType: "application/problem+json",
		},
		{
			description:         "validate: malformed external checks flag",
			query:               "QUERY /v1/validate?external-checks=invalid",
			body:                validYml,
			expectedCode:        400,
			expectedBody:        `{"title":"invalid external-checks parameter","detail":"external-checks must be given once, as true or false","status":400}`,
			expectedContentType: "application/problem+json",
		},
		{
			description:         "validate: invalid file",
			query:               "QUERY /v1/validate",
			body:                invalidYml,
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc: func(t *testing.T, response map[string]any) {
				assert.Equal(t, false, response["valid"])
				results, ok := response["results"].([]any)
				assert.True(t, ok)
				assert.NotEmpty(t, results)
				assert.Nil(t, response["normalized"])
			},
		},
		{
			description:         "validate: malformed YAML",
			query:               "QUERY /v1/validate",
			body:                malformedYml,
			expectedCode:        200,
			expectedContentType: "application/json; charset=utf-8",
			validateFunc: func(t *testing.T, response map[string]any) {
				assert.Equal(t, false, response["valid"])
				results, ok := response["results"].([]any)
				assert.True(t, ok)
				assert.NotEmpty(t, results)
				assert.Nil(t, response["normalized"])
			},
		},
	}

	runTestCases(t, tests)
}

func TestValidatePreflight(t *testing.T) {
	req, err := http.NewRequest(http.MethodOptions, "/v1/validate", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "https://validator.example")
	req.Header.Set("Access-Control-Request-Method", "QUERY")

	res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	assert.Equal(t, http.StatusNoContent, res.StatusCode)
	assert.Contains(t, res.Header.Get("Access-Control-Allow-Methods"), "QUERY")
}

func TestStatusEndpoints(t *testing.T) {
	tests := []TestCase{
		{
			query:               "GET /v1/status",
			expectedCode:        200,
			expectedBody:        `{"v":"dev","commit":"-"}`,
			expectedContentType: "application/json; charset=utf-8",
			expectedHeaders: map[string]string{
				"Cache-Control": "no-cache",
			},
		},
	}

	runTestCases(t, tests)
}

func TestStatusEndpointBuildMetadata(t *testing.T) {
	version, commit := Version, Commit
	t.Cleanup(func() {
		Version = version
		Commit = commit
	})

	Version = "1.2.3"
	Commit = "abc1234"
	app := Setup()

	req, err := http.NewRequest(http.MethodGet, "/v1/status", nil)
	assert.NoError(t, err)

	res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, res.StatusCode)

	body, err := io.ReadAll(res.Body)
	assert.NoError(t, err)
	assert.Equal(t, `{"v":"1.2.3","commit":"abc1234"}`, string(body))
}
