package cmd

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/felipesimis/go-compactify-cli/internal/filesystem"
	"github.com/felipesimis/go-compactify-cli/internal/processing"
	"github.com/felipesimis/go-compactify-cli/internal/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunOperationOutcome(t *testing.T) {
	for _, tc := range []struct {
		name      string
		interrupt bool
	}{
		{"PartialFailure", false},
		{"CancelledDuringProcessing", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			fs := new(mockHelperFS)
			files := []filesystem.FileInfo{
				{Path: "input/a.jpg", RelPath: "a.jpg", Size: 100},
				{Path: "input/b.jpg", RelPath: "b.jpg", Size: 100},
				{Path: "input/c.jpg", RelPath: "c.jpg", Size: 100},
			}
			fs.On("ReadDir", "input").Return(files, nil).Once()
			fs.On("CreateSiblingDir", "input", "-out").Return("input-out", nil).Once()

			var out bytes.Buffer
			calls := 0
			err := RunOperation(AppConfig{InputDir: "input", Concurrency: 1}, OperationConfig{
				Ctx:          ctx,
				FileSystem:   fs,
				Out:          &out,
				OutputSuffix: "-out",
				ProcessorFunc: func(ctx context.Context, task processing.FileTask, stats *utils.ImageProcessingStats) error {
					calls++
					if task.File.RelPath == "b.jpg" {
						if tc.interrupt {
							cancel()
							return ctx.Err()
						}
						return errors.New("synthetic write failure")
					}
					stats.InitialSize.Add(100)
					stats.FinalSize.Add(50)
					stats.ProcessedImages.Add(1)
					return nil
				},
			})
			fs.AssertExpectations(t)
			text := out.String()
			assert.Contains(t, text, "50.00%")
			assert.NotContains(t, text, "Skipped")
			if tc.interrupt {
				require.ErrorIs(t, err, context.Canceled)
				assert.Equal(t, 2, calls)
				assert.Contains(t, text, "Cancelled")
				assert.NotContains(t, text, "Failed")
				assert.NotContains(t, text, "context canceled")
				return
			}
			require.ErrorContains(t, err, "1 of 3")
			assert.Equal(t, 3, calls)
			assert.Contains(t, text, "Failed")
			assert.Contains(t, text, "synthetic write failure")
			assert.NotContains(t, text, "Cancelled")
		})
	}
}
