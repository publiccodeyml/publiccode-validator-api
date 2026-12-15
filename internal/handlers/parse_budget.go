package handlers

import (
	"context"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/publiccodeyml/publiccode-validator-api/v2/internal/common"
	"golang.org/x/sync/semaphore"
)

const (
	// parseBudgetBytes bounds the request bytes parsed at the same time.
	// The YAML parser allocates about 400 times the size of its input, so
	// this keeps the live heap of the validations in progress near 800 MiB.
	parseBudgetBytes = 2 << 20

	// parseWait is how long a request waits for parse budget before the
	// server answers 503.
	parseWait = 10 * time.Second

	// externalChecksBudgetBytes bounds the bodies parsed with external
	// checks at the same time. Those parses keep their memory while they
	// wait on the network, so they have their own budget and cannot make
	// the other validations wait.
	externalChecksBudgetBytes = 1 << 20

	// externalChecksBodyLimit keeps a few slow external checks from taking
	// the whole external checks budget. The largest file in the Italian
	// catalog is about 160 KB.
	externalChecksBodyLimit = 256 << 10

	busyRetryAfterSeconds = 5
)

// parseBudget lets validations parse once their bodies fit in the budget.
type parseBudget struct {
	sem  *semaphore.Weighted
	size int64
	wait time.Duration
}

func newParseBudget(size int64) *parseBudget {
	return &parseBudget{sem: semaphore.NewWeighted(size), size: size, wait: parseWait}
}

// acquire reserves budget for body and returns the function that releases it.
func (b *parseBudget) acquire(ctx fiber.Ctx, body []byte) (func(), error) {
	weight := min(int64(len(body)), b.size)

	waitCtx, cancel := context.WithTimeout(ctx.Context(), b.wait)
	defer cancel()

	if err := b.sem.Acquire(waitCtx, weight); err != nil {
		ctx.Set(fiber.HeaderRetryAfter, strconv.Itoa(busyRetryAfterSeconds))

		return nil, common.ProblemJSONError{
			Code:   "",
			Status: fiber.StatusServiceUnavailable,
			Title:  "server busy",
			Detail: "too many large validations in progress, try again later",
		}
	}

	return func() { b.sem.Release(weight) }, nil
}
