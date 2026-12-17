package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	fiberrecover "github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/publiccodeyml/publiccode-validator-api/v2/internal/common"
	"github.com/publiccodeyml/publiccode-validator-api/v2/internal/handlers"
	"github.com/publiccodeyml/publiccode-validator-api/v2/internal/jsondecoder"
)

var (
	Version = "dev" //nolint:gochecknoglobals // We need this to be set at build
	Commit  = "-"   //nolint:gochecknoglobals // We need this to be set at build
)

var (
	errPortRange          = errors.New("port must be between 0 and 65535")
	errUnexpectedArgument = errors.New("unexpected argument")
)

func main() {
	address, err := listenAddress(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}

	if err != nil {
		log.Fatal(err)
	}

	if err := listen(Setup(), address); err != nil {
		log.Fatal(err)
	}
}

func listenAddress(args []string) (string, error) {
	flags := flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	port := flags.Uint("port", 3000, "port to listen on")

	if err := flags.Parse(args); err != nil {
		return "", fmt.Errorf("parse arguments: %w", err)
	}

	if *port > 65535 {
		return "", fmt.Errorf("%w: got %d", errPortRange, *port)
	}

	if flags.NArg() > 0 {
		return "", fmt.Errorf("%w: %q", errUnexpectedArgument, flags.Arg(0))
	}

	return fmt.Sprintf(":%d", *port), nil
}

func listen(app *fiber.App, address string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Listen(address, fiber.ListenConfig{GracefulContext: ctx}); err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	return nil
}

func Setup() *fiber.App {
	return setup(fiber.Config{
		// Real publiccode.yml files are a few KB, and parsing allocates
		// hundreds of times the size of the body.
		BodyLimit: 1 << 20,
		// Allow 30 seconds to upload the maximum body.
		ReadTimeout: 30 * time.Second,
		// This bounds response writes after the handler, including external checks, returns.
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	})
}

func setup(config fiber.Config) *fiber.App {
	// Decode and validate multipart uploads only after enforcing the body limit.
	config.DisablePreParseMultipartForm = true
	config.ErrorHandler = common.CustomErrorHandler
	// Fiber doesn't set DisallowUnknownFields by default
	// (https://github.com/gofiber/fiber/issues/2601)
	config.JSONDecoder = jsondecoder.UnmarshalDisallowUnknownFields

	config.RequestMethods = append(fiber.DefaultMethods, "QUERY") //nolint:gocritic // We want a new slice here

	app := fiber.New(config)

	// Automatically recover panics in handlers
	app.Use(fiberrecover.New(fiberrecover.Config{
		EnableStackTrace:  true,
		StackTraceHandler: logPanicStack,
	}))

	app.Use(cors.New(cors.Config{
		AllowMethods: []string{"GET", "POST", "HEAD", "PUT", "DELETE", "PATCH", "QUERY"},
	}))

	setupHandlers(app)

	return app
}

// logPanicStack logs where a recovered panic happened, since the client
// only gets a generic 500.
func logPanicStack(_ fiber.Ctx, e any) {
	log.Printf("recovered panic: %v\n%s", e, debug.Stack())
}

func setupHandlers(app *fiber.App) {
	validateHandler := handlers.NewPubliccodeymlValidatorHandler(Version)
	statusHandler := handlers.NewStatus(Version, Commit)

	v1 := app.Group("/v1")

	v1.Get("/status", statusHandler.GetStatus)
	v1.Add([]string{"QUERY"}, "/validate", validateHandler.Query)
	v1.Add([]string{"POST"}, "/validate", validateHandler.Query)
}
