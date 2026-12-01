package handlers

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/italia/publiccode-validator-api/internal/common"
	"github.com/valyala/fasthttp"
)

func contentEncodings(ctx fiber.Ctx) []string {
	var encodings []string

	for _, value := range ctx.Request().Header.PeekAll(fiber.HeaderContentEncoding) {
		for encoding := range strings.SplitSeq(string(value), ",") {
			if encoding = strings.ToLower(strings.TrimSpace(encoding)); encoding != "" {
				encodings = append(encodings, encoding)
			}
		}
	}

	return encodings
}

func validationBody(ctx fiber.Ctx) ([]byte, error) {
	encodings := contentEncodings(ctx)
	if len(encodings) > 5 {
		return nil, fiber.ErrUnsupportedMediaType
	}

	body := ctx.BodyRaw()

	request := fasthttp.AcquireRequest()
	defer fasthttp.ReleaseRequest(request)

	for _, encoding := range slices.Backward(encodings) {
		switch encoding {
		case "identity":
			continue
		case "x-gzip":
			encoding = "gzip"
		case "brotli":
			encoding = "br"
		case "compress", "x-compress":
			return nil, fiber.ErrNotImplemented
		}

		request.SetBodyRaw(body)
		request.Header.SetContentEncoding(encoding)

		decoded, err := request.BodyUncompressedWithLimit(ctx.App().Config().BodyLimit)
		if err != nil {
			return nil, decodingError(err)
		}

		body = decoded
	}

	if len(body) == 0 {
		return nil, common.ProblemJSONError{
			Code: "", Status: fiber.StatusBadRequest, Title: "empty body", Detail: "need a body to validate",
		}
	}

	return documentBody(body, ctx.Get(fiber.HeaderContentType))
}

func documentBody(body []byte, contentType string) ([]byte, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if mediaType != fiber.MIMEMultipartForm {
		return body, nil
	}

	if err != nil {
		return nil, invalidUpload()
	}

	return uploadedDocument(body, params["boundary"])
}

func decodingError(err error) error {
	switch {
	case errors.Is(err, fasthttp.ErrBodyTooLarge):
		return fiber.ErrRequestEntityTooLarge
	case errors.Is(err, fasthttp.ErrContentEncodingUnsupported):
		return fiber.ErrUnsupportedMediaType
	default:
		return common.ProblemJSONError{
			Code: "", Status: fiber.StatusBadRequest, Title: "invalid compressed body", Detail: "cannot decode request body",
		}
	}
}

func invalidUpload() error {
	return common.ProblemJSONError{
		Code: "", Status: fiber.StatusBadRequest, Title: "invalid form upload",
		Detail: "send exactly one nonempty file in the file field",
	}
}

func uploadedDocument(body []byte, boundary string) ([]byte, error) {
	reader := multipart.NewReader(bytes.NewReader(body), boundary)

	var document []byte

	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil || document != nil {
			return nil, invalidUpload()
		}

		if part.FormName() != "file" || part.FileName() == "" {
			return nil, invalidUpload()
		}

		document, err = io.ReadAll(part)
		if err != nil || len(document) == 0 {
			return nil, invalidUpload()
		}
	}

	if document == nil {
		return nil, invalidUpload()
	}

	return document, nil
}
