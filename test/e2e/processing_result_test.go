//go:build e2e

package e2e

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var resultANSI = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

func resultExit(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	require.True(t, errors.As(err, &exit), "could not execute CLI: %v", err)
	return exit.ExitCode()
}

func resultCount(t *testing.T, text, label string, want int) {
	t.Helper()
	match := regexp.MustCompile(`\b` + label + `[ \t]+([0-9]+)\b`).FindStringSubmatch(text)
	if len(match) == 0 {
		if want != 0 || label == "Processed" || label == "Total" {
			t.Errorf("missing %s (expected %d)", label, want)
		}
		return
	}
	assert.Equal(t, strconv.Itoa(want), match[1], label)
}

func resultFixture(t *testing.T, count int) (string, []byte) {
	t.Helper()
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "image", "testdata", "sample.jpeg"))
	require.NoError(t, err)
	for _, folder := range []string{"in", "out"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, folder), 0755))
	}
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("%04d.jpg", i)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "in", name), data, 0644))
	}
	return dir, data
}

func (suite *E2ETestSuite) TestCLI_ProcessingResult() {
	for _, tc := range []struct {
		name                         string
		good, bad, existing, blocked int
	}{
		{"Valid", 10, 0, 0, 0},
		{"Corrupt", 0, 10, 0, 0},
		{"Mixed", 5, 5, 0, 0},
		{"Existing", 0, 0, 10, 0},
		{"ExistingAndCorrupt", 0, 5, 5, 0},
		{"Empty", 0, 0, 0, 0},
		{"WriteFailure", 0, 0, 0, 1},
	} {
		suite.Run(tc.name, func() {
			t := suite.T()
			total := tc.good + tc.bad + tc.existing + tc.blocked
			dir, source := resultFixture(t, total)
			out := filepath.Join(dir, "out")
			args := []string{"convert", "-i", "in", "-o", "out", "-f", "webp", "-c", "2"}
			if tc.existing > 0 {
				_, stderr, err := suite.runIsolatedCLI(dir, args...)
				require.NoError(t, err, "%s", stderr)
				for i := tc.existing; i < total; i++ {
					require.NoError(t, os.Remove(filepath.Join(out, fmt.Sprintf("%04d.webp", i))))
				}
			}
			stamp := time.Unix(1600000000, 0)
			for i := 0; i < tc.existing; i++ {
				path := filepath.Join(out, fmt.Sprintf("%04d.webp", i))
				require.NoError(t, os.Chtimes(path, stamp, stamp))
			}
			for i := tc.existing; i < tc.existing+tc.bad; i++ {
				path := filepath.Join(dir, "in", fmt.Sprintf("%04d.jpg", i))
				require.NoError(t, os.WriteFile(path, bytes.Repeat([]byte("invalid"), 4096), 0644))
			}
			if tc.blocked > 0 {
				require.NoError(t, os.Mkdir(filepath.Join(out, "0000.webp.tmp"), 0755))
			}
			stdout, stderr, err := suite.runIsolatedCLI(dir, args...)
			code := resultExit(t, err)
			text := resultANSI.ReplaceAllString(stdout+"\n"+stderr, "")
			t.Logf("exit=%d\n%s", code, text)
			failed := tc.bad + tc.blocked
			wantExit := 0
			if failed > 0 {
				wantExit = 1
			}
			assert.Equal(t, wantExit, code, "exit code")
			if total == 0 {
				assert.Contains(t, text, "No files found")
			} else {
				resultCount(t, text, "Total", total)
				resultCount(t, text, "Processed", tc.good)
				resultCount(t, text, "Skipped", tc.existing)
				resultCount(t, text, "Failed", failed)
				resultCount(t, text, "Cancelled", 0)
			}
			files, err := os.ReadDir(out)
			require.NoError(t, err)
			assert.Len(t, files, tc.good+tc.existing+tc.blocked)
			size := 0
			for i := 0; i < total; i++ {
				path := filepath.Join(out, fmt.Sprintf("%04d.webp", i))
				if i >= tc.existing && i < tc.existing+failed {
					assert.NoFileExists(t, path)
					continue
				}
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				_, format, err := image.Decode(bytes.NewReader(data))
				require.NoError(t, err)
				assert.Equal(t, "webp", format)
				if i < tc.existing {
					info, err := os.Stat(path)
					require.NoError(t, err)
					assert.Equal(t, stamp.Unix(), info.ModTime().Unix(), "overwritten %s", path)
				} else {
					size += len(data)
				}
			}
			if tc.good == 0 {
				assert.NotRegexp(t, `Reduction[ \t]+-?[0-9.]+%`, text, "no valid savings denominator")
			} else {
				initial := tc.good * len(source)
				reduction := 100 * (float64(initial-size) / float64(initial))
				assert.Regexp(t, `Reduction[ \t]+`+regexp.QuoteMeta(fmt.Sprintf("%.2f%%", reduction)), text)
			}
		})
	}
}

func (suite *E2ETestSuite) TestCLI_ProcessingResultInterrupt() {
	t := suite.T()
	if runtime.GOOS == "windows" {
		t.Skip("os.Interrupt requires a Unix test host")
	}
	const total = 500
	dir, _ := resultFixture(t, total)
	t.Setenv("HOME", t.TempDir())
	cmd, cancel := suite.buildCommand(30*time.Second, dir, nil,
		"convert", "-i", "in", "-o", "out", "-f", "webp", "-c", "1")
	defer cancel()
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	require.NoError(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			t.Fatalf("process ended before interrupt: %v", err)
		case <-tick.C:
			files, err := filepath.Glob(filepath.Join(dir, "out", "*.webp"))
			require.NoError(t, err)
			if len(files) == 0 {
				continue
			}
			require.NoError(t, cmd.Process.Signal(os.Interrupt))
			code := resultExit(t, <-done)
			text := resultANSI.ReplaceAllString(output.String(), "")
			files, err = filepath.Glob(filepath.Join(dir, "out", "*.webp"))
			require.NoError(t, err)
			t.Logf("exit=%d completed=%d/%d", code, len(files), total)
			if summary := regexp.MustCompile("OPERATION[^\\n]*").FindStringIndex(text); summary != nil {
				end := min(len(text), summary[0]+1800)
				t.Logf("%s", text[summary[0]:end])
			}
			assert.Equal(t, 130, code)
			assert.Positive(t, len(files))
			assert.Less(t, len(files), total)
			resultCount(t, text, "Total", total)
			resultCount(t, text, "Processed", len(files))
			resultCount(t, text, "Cancelled", total-len(files))
			resultCount(t, text, "Failed", 0)
			resultCount(t, text, "Skipped", 0)
			tmp, err := filepath.Glob(filepath.Join(dir, "out", "*.tmp"))
			require.NoError(t, err)
			assert.Empty(t, tmp)
			return
		}
	}
}
