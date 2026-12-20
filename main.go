package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/felipesimis/go-compactify-cli/cmd"
	"github.com/felipesimis/go-compactify-cli/internal/ui"
)

func main() {
	if err := cmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, ui.Error(err.Error()))
		if errors.Is(err, context.Canceled) {
			os.Exit(130)
		}
		os.Exit(1)
	}
}
