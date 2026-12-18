package handlers

import (
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	publiccodeParser "github.com/publiccodeyml/libpubliccode/v5"
	"github.com/publiccodeyml/publiccode-validator-api/v2/internal/common"
)

type PubliccodeymlValidatorHandler struct {
	parser               *publiccodeParser.Parser
	parserExternalChecks *publiccodeParser.Parser
	budget               *parseBudget
	externalBudget       *parseBudget
	externalTimeout      time.Duration
}

// NewPubliccodeymlValidatorHandler returns a handler whose external checks
// identify this API, at the given version, to the sites they request.
func NewPubliccodeymlValidatorHandler(version string) *PubliccodeymlValidatorHandler {
	parser, err := publiccodeParser.NewParser(publiccodeParser.ParserConfig{DisableExternalChecks: true})
	if err != nil {
		panic("can't create a publiccode.yml parser: " + err.Error())
	}

	parserExternalChecks, err := publiccodeParser.NewParser(externalChecksConfig(version))
	if err != nil {
		panic("can't create a publiccode.yml parser: " + err.Error())
	}

	return &PubliccodeymlValidatorHandler{
		parser:               parser,
		parserExternalChecks: parserExternalChecks,
		budget:               newParseBudget(parseBudgetBytes),
		externalBudget:       newParseBudget(externalChecksBudgetBytes),
		externalTimeout:      externalChecksTimeout,
	}
}

func externalChecksConfig(version string) publiccodeParser.ParserConfig {
	return publiccodeParser.ParserConfig{
		UserAgent: "publiccode-validator-api/" + version +
			" (+https://github.com/publiccodeyml/publiccode-validator-api) " + publiccodeParser.UserAgent(),
	}
}

func (vh *PubliccodeymlValidatorHandler) Query(ctx fiber.Ctx) error {
	var normalized *string

	parser, invalidExternalChecks := vh.parserForExternalChecks(ctx)
	if invalidExternalChecks {
		return common.Error(
			fiber.StatusBadRequest,
			"invalid external-checks parameter",
			"external-checks must be given once, as true or false",
		)
	}

	body, err := validationBody(ctx)
	if err != nil {
		return err
	}

	parsed, release, err := vh.parse(ctx, body, parser)
	defer release()

	if problem, ok := errors.AsType[common.ProblemJSONError](err); ok {
		return problem
	}

	results, valid := validationResults(err)
	if onlyTransientErrors(results) {
		return unavailable(ctx, results)
	}

	if valid && parsed != nil {
		yaml, err := parsed.ToYAML()
		if err == nil {
			s := string(yaml)
			normalized = &s
		}
	}

	return ctx.JSON(fiber.Map{"valid": valid, "results": results, "normalized": normalized})
}

func (vh *PubliccodeymlValidatorHandler) parserForExternalChecks(ctx fiber.Ctx) (*publiccodeParser.Parser, bool) {
	args := ctx.Request().URI().QueryArgs()
	if !args.Has("external-checks") {
		return vh.parser, false
	}

	values := args.PeekMulti("external-checks")
	if len(values) != 1 {
		return nil, true
	}

	switch string(values[0]) {
	case "true":
		return vh.parserExternalChecks, false
	case "false":
		return vh.parser, false
	default:
		return nil, true
	}
}

// validationResults returns the results in err and whether none of them is an error.
func validationResults(err error) (publiccodeParser.ValidationResults, bool) {
	results := make(publiccodeParser.ValidationResults, 0)
	valid := true

	if validationResults, ok := errors.AsType[publiccodeParser.ValidationResults](err); ok {
		for _, res := range validationResults {
			if _, ok := errors.AsType[publiccodeParser.ValidationError](res); ok {
				valid = false
			}

			results = append(results, res)
		}
	}

	return results, valid
}
