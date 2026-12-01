package handlers

import (
	"errors"
	"strconv"

	"github.com/gofiber/fiber/v3"
	publiccodeParser "github.com/publiccodeyml/libpubliccode/v5"
)

// retryAfterSeconds is the wait suggested to clients when external checks
// fail only because hosts rate limited them or timed out. libpubliccode has
// already retried by then, so suggest a wait of the same order as its backoff.
const retryAfterSeconds = 60

type unavailableProblem struct {
	Title   string                             `json:"title"`
	Detail  string                             `json:"detail"`
	Status  int                                `json:"status"`
	Results publiccodeParser.ValidationResults `json:"results"`
}

// onlyTransientErrors reports whether results hold errors and every one of
// them is a network check that was rate limited or timed out, which says
// nothing about the file.
func onlyTransientErrors(results publiccodeParser.ValidationResults) bool {
	found := false

	for _, res := range results {
		if _, ok := errors.AsType[publiccodeParser.ValidationError](res); !ok {
			continue
		}

		if !errors.Is(res, publiccodeParser.ErrRateLimited) && !errors.Is(res, publiccodeParser.ErrTimeout) {
			return false
		}

		found = true
	}

	return found
}

func unavailable(ctx fiber.Ctx, results publiccodeParser.ValidationResults) error {
	ctx.Set(fiber.HeaderRetryAfter, strconv.Itoa(retryAfterSeconds))
	ctx.Status(fiber.StatusServiceUnavailable)

	return ctx.JSON(unavailableProblem{
		Title:   "external checks unavailable",
		Detail:  "hosts in the file rate limited the checks or timed out, try again later",
		Status:  fiber.StatusServiceUnavailable,
		Results: results,
	}, "application/problem+json")
}
