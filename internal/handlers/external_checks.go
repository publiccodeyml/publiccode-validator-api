package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	publiccodeParser "github.com/publiccodeyml/libpubliccode/v5"
	"github.com/publiccodeyml/publiccode-validator-api/v2/internal/common"
)

const (
	maxExternalCheckURLs  = 50
	externalChecksTimeout = 30 * time.Second
)

// externalCheckURLs counts the distinct URLs and paths libpubliccode's
// validateFieldsV0 can check. It checks each resolved URL once per document,
// so a URL repeated across fields or languages costs one request.
func externalCheckURLs(parsed publiccodeParser.PublicCode) int {
	document, ok := parsed.(publiccodeParser.PublicCodeV0)
	if !ok {
		// Review the network checks before enabling a new parser version.
		return maxExternalCheckURLs + 1
	}

	urls := map[string]struct{}{}
	add := func(u string) { urls[u] = struct{}{} }

	for _, u := range []*publiccodeParser.URL{document.URL, document.LandingURL, document.Roadmap} {
		if u != nil {
			add(u.String())
		}
	}

	for _, desc := range document.Description {
		for _, u := range []*publiccodeParser.URL{desc.Documentation, desc.APIDocumentation} {
			if u != nil {
				add(u.String())
			}
		}

		for _, screenshot := range desc.Screenshots {
			add(screenshot)
		}
	}

	for _, path := range []*string{document.Logo, document.MonochromeLogo, document.Legal.AuthorsFile} {
		if path != nil {
			add(*path)
		}
	}

	return len(urls)
}

// parse parses body with parser under the matching parse budget. The
// returned function releases the budget still held, so the caller can
// normalize the document within it.
//
//nolint:ireturn // libpubliccode returns version specific documents through PublicCode.
func (vh *PubliccodeymlValidatorHandler) parse(
	ctx fiber.Ctx, body []byte, parser *publiccodeParser.Parser,
) (publiccodeParser.PublicCode, func(), error) {
	external := parser == vh.parserExternalChecks
	if external && len(body) > externalChecksBodyLimit {
		return nil, func() {}, common.ProblemJSONError{
			Code:   "",
			Status: fiber.StatusRequestEntityTooLarge,
			Title:  "request body too large for external checks",
			Detail: "external checks allow request bodies up to 256 KiB",
		}
	}

	release, err := vh.budget.acquire(ctx, body)
	if err != nil {
		return nil, func() {}, err
	}

	parsed, err := vh.parser.ParseStream(bytes.NewReader(body))
	if external && parsed != nil {
		release()

		if externalCheckURLs(parsed) > maxExternalCheckURLs {
			return nil, func() {}, fmt.Errorf("external checks: %w", common.Error(
				fiber.StatusUnprocessableEntity,
				"too many external check URLs",
				"external checks allow at most 50 distinct URLs per document",
			))
		}

		release, err = vh.externalBudget.acquire(ctx, body)
		if err != nil {
			return nil, func() {}, err
		}

		parsed, err = vh.parseExternal(ctx, body)
	}

	if err != nil {
		return parsed, release, fmt.Errorf("parse publiccode.yml: %w", err)
	}

	return parsed, release, nil
}

//nolint:ireturn // libpubliccode returns version specific documents through PublicCode.
func (vh *PubliccodeymlValidatorHandler) parseExternal(
	ctx fiber.Ctx, body []byte,
) (publiccodeParser.PublicCode, error) {
	checkCtx, cancel := context.WithTimeout(ctx.Context(), vh.externalTimeout)
	defer cancel()

	parsed, err := vh.parserExternalChecks.ParseStreamWithContext(checkCtx, bytes.NewReader(body))
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		ctx.Set(fiber.HeaderRetryAfter, strconv.Itoa(retryAfterSeconds))

		return nil, common.ProblemJSONError{
			Code:   "",
			Status: fiber.StatusServiceUnavailable,
			Title:  "external checks unavailable",
			Detail: "external checks did not finish in time, try again later",
		}
	}

	if err != nil {
		return parsed, fmt.Errorf("external checks: %w", err)
	}

	return parsed, nil
}
