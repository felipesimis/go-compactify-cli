package cmd

import (
	"regexp"
	"testing"

	"github.com/felipesimis/go-compactify-cli/internal/utils"
	"github.com/stretchr/testify/assert"
)

func TestDynamicSizeSummary(t *testing.T) {
	const (
		kib = 1 << 10
		mib = 1 << 20
		gib = 1 << 30
	)
	ansi := regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")
	for _, tc := range []struct {
		name          string
		before, after uint64
		original      string
		final         string
		change        string
		percent       string
	}{
		{"Bytes", 512, 256, "512 B", "256 B", "256 B", "50.00%"},
		{"BelowKiB", 1023, 1022, "1023 B", "1022 B", "1 B", "0.10%"},
		{"ExactKiB", kib, 512, "1.00 KiB", "512 B", "512 B", "50.00%"},
		{"SmallJPEG", 3789, 1609, "3.70 KiB", "1.57 KiB", "2.13 KiB", "57.53%"},
		{"ExactMiB", mib, kib, "1.00 MiB", "1.00 KiB", "1023.00 KiB", "99.90%"},
		{"MiB", 10 * mib, 5 * mib, "10.00 MiB", "5.00 MiB", "5.00 MiB", "50.00%"},
		{"ExactGiB", gib, gib / 2, "1.00 GiB", "512.00 MiB", "512.00 MiB", "50.00%"},
		{"Growth", 10000, 23037, "9.77 KiB", "22.50 KiB", "12.73 KiB", "130.37%"},
		{"OneByteGrowth", 1023, kib, "1023 B", "1.00 KiB", "1 B", "0.10%"},
		{"Unchanged", kib, kib, "1.00 KiB", "1.00 KiB", "", ""},
		{"NoProcessedImages", 0, 0, "0 B", "0 B", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			builder := utils.NewResultBuilder(utils.RealTimeProvider{}).
				SetTotalImages(1).
				SetOriginalBytes(tc.before).
				SetProcessedBytes(tc.after).
				SetOutputDirectory("out")
			if tc.before == 0 {
				builder.SetSkippedImages(1)
			} else {
				builder.SetProcessedImages(1)
			}
			text := ansi.ReplaceAllString(RenderProcessSummary(builder.Build()), "")
			t.Logf("\n%s", text)
			row := func(label, value string) {
				t.Helper()
				assert.Regexp(t, regexp.QuoteMeta(label)+`[ \t]+`+regexp.QuoteMeta(value)+`([ \t│]|$)`, text)
			}
			row("Original", tc.original)
			row("After", tc.final)
			assert.NotContains(t, text, "-0.00")
			switch {
			case tc.before == 0:
				assert.Contains(t, text, "N/A")
				assert.NotContains(t, text, "%")
				assert.NotContains(t, text, "Unchanged")
			case tc.before == tc.after:
				assert.Contains(t, text, "Unchanged")
				assert.NotContains(t, text, "Saved")
				assert.NotContains(t, text, "Growth")
			case tc.before > tc.after:
				row("Saved", tc.change)
				row("Reduction", tc.percent)
				assert.NotContains(t, text, "Growth")
			default:
				row("Increased", tc.change)
				row("Growth", tc.percent)
				assert.NotContains(t, text, "Saved")
				assert.NotContains(t, text, "Reduction")
			}
		})
	}
}
