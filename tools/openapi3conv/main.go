// Command openapi3conv converts docs/swagger.json (Swagger 2.0) into an OpenAPI 3 document.
package main

import (
	"flag"
	"fmt"
	"os"

	"go-backend/internal/openapi3conv"
)

const outputMode = 0o644

func main() {
	in := flag.String("in", "docs/swagger.json", "Swagger 2.0 input")
	out := flag.String("out", "cmd/shoplannerctl/openapi3.gen.json", "OpenAPI 3 output")
	flag.Parse()

	if err := run(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, "openapi3conv:", err)
		os.Exit(1)
	}
}

func run(in, out string) error {
	data, err := os.ReadFile(in)
	if err != nil {
		return fmt.Errorf("read %s: %w", in, err)
	}

	converted, err := openapi3conv.Convert(data)
	if err != nil {
		return fmt.Errorf("convert: %w", err)
	}

	if err := os.WriteFile(out, converted, outputMode); err != nil {
		return fmt.Errorf("write %s: %w", out, err)
	}

	return nil
}
