//go:build e2e

package e2e

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const configNotice = "Using config file: "

func (suite *E2ETestSuite) runIsolatedCLI(dir string, args ...string) (string, string, error) {
	suite.T().Helper()
	home := suite.T().TempDir()
	env := suite.cleanEnv()
	for i, entry := range env {
		if strings.HasPrefix(entry, "HOME=") {
			env = append(env[:i], env[i+1:]...)
			break
		}
	}
	env = append(env, "HOME="+home, "USERPROFILE="+home)

	cmd, cancel := suite.buildCommand(10*time.Second, dir, env, args...)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func (suite *E2ETestSuite) TestCLI_ShouldDisplayConfigPath_WhenLocalConfigIsLoaded() {
	dir := suite.T().TempDir()
	path := filepath.Join(dir, "config.yaml")
	suite.Require().NoError(os.Mkdir(filepath.Join(dir, "images"), 0755))
	suite.Require().NoError(os.WriteFile(path, []byte("input: images\n"), 0644))

	stdout, stderr, err := suite.runIsolatedCLI(dir, "convert", "--format", "webp", "--output", "out")

	suite.Require().NoError(err, "stderr: %s", stderr)
	suite.Contains(stderr, configNotice+path)
	suite.NotContains(stdout, configNotice)
}

func (suite *E2ETestSuite) TestCLI_ShouldDisplayConfigPath_WhenExplicitConfigIsProvided() {
	dir := suite.T().TempDir()
	local := filepath.Join(dir, "config.yaml")
	custom := filepath.Join(dir, "custom.yaml")
	suite.Require().NoError(os.Mkdir(filepath.Join(dir, "images"), 0755))
	suite.Require().NoError(os.WriteFile(local, []byte("concurrency: 1\n"), 0644))
	suite.Require().NoError(os.WriteFile(custom, []byte("input: images\n"), 0644))

	stdout, stderr, err := suite.runIsolatedCLI(dir, "convert", "--format", "webp", "--output", "out", "--config", custom)

	suite.Require().NoError(err, "stderr: %s", stderr)
	suite.Contains(stderr, configNotice+custom)
	suite.NotContains(stderr, configNotice+local)
	suite.NotContains(stdout, configNotice)
}

func (suite *E2ETestSuite) TestCLI_ShouldNotDisplayConfigPath_WhenNoConfigExists() {
	dir := suite.T().TempDir()
	suite.Require().NoError(os.Mkdir(filepath.Join(dir, "images"), 0755))

	stdout, stderr, err := suite.runIsolatedCLI(dir, "convert", "--format", "webp", "--input", "images", "--output", "out")

	suite.Require().NoError(err, "stderr: %s", stderr)
	suite.NotContains(stdout, configNotice)
	suite.NotContains(stderr, configNotice)
	suite.NotContains(stderr, "Error reading config file")
}

func (suite *E2ETestSuite) TestCLI_ShouldFinalizeCPUProfile_WhenCommandFails() {
	dir := suite.T().TempDir()
	path := filepath.Join(dir, "cpu.prof")

	_, stderr, err := suite.runIsolatedCLI(dir, "convert", "--input", ".", "--format", "invalid", "--cpuprofile", path)

	var exitErr *exec.ExitError
	suite.Require().ErrorAs(err, &exitErr, "stderr: %s", stderr)
	suite.Require().Equal(1, exitErr.ExitCode(), "stderr: %s", stderr)
	suite.Require().Contains(stderr, "invalid format")

	data, err := os.ReadFile(path)
	suite.Require().NoError(err)
	reader, err := gzip.NewReader(bytes.NewReader(data))
	suite.Require().NoError(err)
	defer reader.Close()

	n, err := io.Copy(io.Discard, reader)
	suite.Require().NoError(err)
	suite.Positive(n)
}
