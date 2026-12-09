package handlers

import (
	"errors"
	"strconv"

	"github.com/gofiber/fiber/v3"
	publiccodeParser "github.com/publiccodeyml/libpubliccode/v5"
)

// retryAfterSeconds is the wait suggested to clients when external checks
// fail only because hosts rate limited them, timed out or were briefly down.
// libpubliccode has already retried rate limits by then, so suggest a wait of
// the same order as its backoff.
const retryAfterSeconds = 60

type unavailableProblem struct {
	Title   string                             `json:"title"`
	Detail  string                             `json:"detail"`
	Status  int                                `json:"status"`
	Results publiccodeParser.ValidationResults `json:"results"`
}

// onlyTransientErrors reports whether results hold errors and every one of
// them is a network check that was rate limited, timed out or hit a server
// answering 502, 503 or 504, which says nothing about the file.
func onlyTransientErrors(results publiccodeParser.ValidationResults) bool {
	found := false

	for _, res := range results {
		if _, ok := errors.AsType[publiccodeParser.ValidationError](res); !ok {
			continue
		}

		if !transient(res) {
			return false
		}

		found = true
	}

	return found
}

func transient(err error) bool {
	return errors.Is(err, publiccodeParser.ErrRateLimited) ||
		errors.Is(err, publiccodeParser.ErrTimeout) ||
		errors.Is(err, publiccodeParser.ErrServerUnavailable)
}

func unavailable(ctx fiber.Ctx, results publiccodeParser.ValidationResults) error {
	ctx.Set(fiber.HeaderRetryAfter, strconv.Itoa(retryAfterSeconds))
	ctx.Status(fiber.StatusServiceUnavailable)

	return ctx.JSON(unavailableProblem{
		Title:   "external checks unavailable",
		Detail:  "hosts in the file rate limited the checks, timed out or were unavailable, try again later",
		Status:  fiber.StatusServiceUnavailable,
		Results: results,
	}, "application/problem+json")
}
