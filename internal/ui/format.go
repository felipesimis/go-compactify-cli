package ui

import (
	"fmt"
	"math"
)

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := [...]string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	value := float64(n) / 1024
	i := 0
	for value >= 1023.995 && i < len(units)-1 {
		value /= 1024
		i++
	}
	return fmt.Sprintf("%.2f %s", value, units[i])
}

func ImpactPanel(original, after, saved int64, reduction float64) Panel {
	items := []Item{
		{Label: "Original", Value: formatBytes(original)},
		{Label: "After", Value: formatBytes(after)},
		{},
	}
	switch {
	case original == 0:
		items = append(items, Item{Label: "Reduction", Value: "N/A"})
	case saved == 0:
		items = append(items, Item{Label: "Status", Value: "Unchanged"})
	default:
		sizeLabel, ratioLabel, tone := "Saved", "Reduction", Positive
		if saved < 0 {
			sizeLabel, ratioLabel, tone = "Increased", "Growth", Warning
			saved = -saved
		}
		percent := fmt.Sprintf("%.2f%%", math.Abs(reduction))
		if percent == "0.00%" {
			percent = "<0.01%"
		}
		items = append(items,
			Item{Label: sizeLabel, Value: formatBytes(saved), Tone: tone},
			Item{Label: ratioLabel, Value: percent, Tone: tone},
		)
	}
	return Panel{Title: "IMPACT", Items: items}
}

func FormatImageCount(count int) string {
	if count == 1 {
		return "1 image"
	}
	return fmt.Sprintf("%d images", count)
}
