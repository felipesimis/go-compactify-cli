package cmd

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"
)

type RootTestSuite struct {
	suite.Suite
	configName string
	rootCmd    *RootCommand
}

func (suite *RootTestSuite) SetupTest() {
	tmpDir := suite.T().TempDir()
	suite.configName = "config.yaml"
	suite.T().Chdir(tmpDir)

	suite.T().Setenv("HOME", tmpDir)
	suite.T().Setenv("USERPROFILE", tmpDir)

	for _, env := range os.Environ() {
		if strings.HasPrefix(env, "COMPACTIFY_") {
			parts := strings.SplitN(env, "=", 2)[0]
			suite.T().Setenv(parts, "")
			suite.Require().NoError(os.Unsetenv(parts))
		}
	}

	viper.Reset()
	suite.T().Cleanup(viper.Reset)

	suite.rootCmd = NewRootCmd()

	suite.rootCmd.AddCommand(&cobra.Command{
		Use: "dummy",
		Run: func(cmd *cobra.Command, args []string) {},
	})

	suite.rootCmd.SetOut(io.Discard)
	suite.rootCmd.SetErr(io.Discard)
}

func (suite *RootTestSuite) TestShould_UseConcurrencyFromFile_When_NoFlagIsProvided() {
	configContent := "concurrency: 4\ninput: ./fake-dir\n"
	suite.Require().NoError(os.WriteFile(suite.configName, []byte(configContent), 0644))

	suite.rootCmd.SetArgs([]string{"dummy"})
	err := suite.rootCmd.Execute()
	suite.NoError(err)

	cfg := loadAppConfig()
	suite.Equal(4, cfg.Concurrency)
}

func (suite *RootTestSuite) TestShould_PrioritizeEnvVar_Over_ConfigFile() {
	configContent := "concurrency: 4\ninput: ./fake-dir\n"
	suite.Require().NoError(os.WriteFile(suite.configName, []byte(configContent), 0644))

	suite.T().Setenv("COMPACTIFY_CONCURRENCY", "12")

	suite.rootCmd.SetArgs([]string{"dummy"})
	err := suite.rootCmd.Execute()
	suite.NoError(err)

	cfg := loadAppConfig()
	suite.Equal(12, cfg.Concurrency, "should prioritize environment variable over config file")
}

func (suite *RootTestSuite) TestShould_PrioritizeFlag_Over_EnvVar_And_ConfigFile() {
	configContent := "concurrency: 4\ninput: ./fake-dir\n"
	suite.Require().NoError(os.WriteFile(suite.configName, []byte(configContent), 0644))

	suite.T().Setenv("COMPACTIFY_CONCURRENCY", "12")

	suite.rootCmd.SetArgs([]string{"dummy", "--concurrency", "2"})
	err := suite.rootCmd.Execute()
	suite.NoError(err)

	cfg := loadAppConfig()
	suite.Equal(2, cfg.Concurrency, "should prioritize command-line flag over environment variable and config file")
}

func (suite *RootTestSuite) TestShould_ReturnError_When_InputFlagIsMissing() {
	suite.rootCmd.SetArgs([]string{"dummy"})
	err := suite.rootCmd.Execute()

	suite.Require().Error(err)
	suite.Contains(err.Error(), "required flag \"input\" (-i) not set")
}

func (suite *RootTestSuite) TestShould_ShowWarning_When_ConcurrencyIsTooHigh() {
	buf := new(bytes.Buffer)
	suite.rootCmd.SetOut(buf)
	suite.rootCmd.SetErr(buf)

	suite.rootCmd.SetArgs([]string{"dummy", "--input", "./fake-dir", "--concurrency", "1000"})
	err := suite.rootCmd.Execute()

	suite.NoError(err)
	suite.Contains(buf.String(), "WARNING: Concurrency set very high")
}

func (suite *RootTestSuite) TestShould_LoadSpecificConfigFile_When_ConfigFlagIsProvided() {
	customConfigFile := "custom_config.yaml"
	suite.Require().NoError(os.WriteFile(customConfigFile, []byte("concurrency: 5\ninput: ./fake-dir\n"), 0644))

	suite.rootCmd.SetArgs([]string{"dummy", "--config", customConfigFile})
	err := suite.rootCmd.Execute()
	suite.NoError(err)

	cfg := loadAppConfig()
	suite.Equal(5, cfg.Concurrency, "should load concurrency from specified config file")
}

func (suite *RootTestSuite) TestShould_ReturnError_When_CPUProfileCreateFails() {
	badPath := filepath.Join(suite.T().TempDir(), "nonexistent_dir", "cpu.prof")

	suite.rootCmd.SetArgs([]string{"dummy", "--input", "./fake-dir", "--cpuprofile", badPath})
	err := suite.rootCmd.Execute()

	suite.Require().Error(err)
	suite.Contains(err.Error(), "could not create CPU profile")
}

func (suite *RootTestSuite) TestShould_ReturnError_When_CPUProfileAlreadyRunning() {
	suite.Require().NoError(pprof.StartCPUProfile(io.Discard))
	defer pprof.StopCPUProfile()

	profFile := filepath.Join(suite.T().TempDir(), "cpu.prof")
	suite.rootCmd.SetArgs([]string{"dummy", "--input", "./fake-dir", "--cpuprofile", profFile})

	err := suite.rootCmd.Execute()

	suite.Require().Error(err)
	suite.Contains(err.Error(), "could not start CPU profile")
	suite.Error(pprof.StartCPUProfile(io.Discard))
}

func (suite *RootTestSuite) assertCPUProfileFinished(path string) {
	suite.T().Helper()
	suite.Nil(suite.rootCmd.cpuProfile)

	err := pprof.StartCPUProfile(io.Discard)
	pprof.StopCPUProfile()
	suite.Require().NoError(err)

	data, err := os.ReadFile(path)
	suite.Require().NoError(err)
	reader, err := gzip.NewReader(bytes.NewReader(data))
	suite.Require().NoError(err)
	defer reader.Close()
	n, err := io.Copy(io.Discard, reader)
	suite.Require().NoError(err)
	suite.Positive(n)
}

func (suite *RootTestSuite) TestShould_StopCPUProfile_When_ValidationFails() {
	path := filepath.Join(suite.T().TempDir(), "validation.prof")
	suite.rootCmd.SetArgs([]string{"dummy", "--cpuprofile", path})

	err := suite.rootCmd.Execute()

	suite.Require().ErrorContains(err, "required flag \"input\"")
	suite.assertCPUProfileFinished(path)
}

func (suite *RootTestSuite) TestShould_StopCPUProfile_When_RunEFails() {
	path := filepath.Join(suite.T().TempDir(), "failed.prof")
	want := errors.New("processing failed")
	var active *os.File
	suite.rootCmd.AddCommand(&cobra.Command{
		Use: "fail",
		RunE: func(cmd *cobra.Command, args []string) error {
			active = suite.rootCmd.cpuProfile
			return want
		},
	})
	suite.rootCmd.SetArgs([]string{"fail", "--input", "./fake-dir", "--cpuprofile", path})

	err := suite.rootCmd.ExecuteContext(suite.T().Context())

	suite.Require().ErrorIs(err, want)
	suite.Require().NotNil(active)
	_, err = active.Write([]byte("closed?"))
	suite.ErrorIs(err, os.ErrClosed)
	suite.assertCPUProfileFinished(path)
}

func (suite *RootTestSuite) TestShould_StopCPUProfile_When_CommandSucceeds() {
	path := filepath.Join(suite.T().TempDir(), "success.prof")
	suite.rootCmd.SetArgs([]string{"dummy", "--input", "./fake-dir", "--cpuprofile", path})

	suite.Require().NoError(suite.rootCmd.Execute())
	suite.assertCPUProfileFinished(path)
}

func (suite *RootTestSuite) TestExecute_ShouldCreateMemProfile_When_FlagIsProvided() {
	profFile := filepath.Join(suite.T().TempDir(), "mem.prof")

	oldArgs := os.Args
	os.Args = []string{"compactify", "help", "--memprofile", profFile}
	defer func() { os.Args = oldArgs }()

	suite.captureExecution(&os.Stdout)

	info, err := os.Stat(profFile)
	suite.Require().NoError(err, "Memory profile file should be created")
	suite.Greater(info.Size(), int64(0), "Memory profile should not be empty")
}

func (suite *RootTestSuite) TestExecute_ShouldPrintError_When_MemProfileCreateFails() {
	badPath := filepath.Join(suite.T().TempDir(), "nonexistent_dir", "mem.prof")

	oldArgs := os.Args
	os.Args = []string{"compactify", "help", "--memprofile", badPath}
	defer func() { os.Args = oldArgs }()

	output := suite.captureExecution(&os.Stderr)

	suite.Contains(output, "Error creating memory profile file")
}

func (suite *RootTestSuite) TestShould_PrintError_When_ConfigFileIsCorrupted() {
	corruptedContent := "concurrency: [invalid-syntax\ninput: ./fake-dir\n"
	suite.Require().NoError(os.WriteFile(suite.configName, []byte(corruptedContent), 0644))

	var stdout, stderr bytes.Buffer
	suite.rootCmd.SetOut(&stdout)
	suite.rootCmd.SetErr(&stderr)

	suite.rootCmd.SetArgs([]string{"dummy", "--input", "./fake-dir"})
	err := suite.rootCmd.Execute()

	suite.Require().NoError(err)
	suite.Empty(stdout.String())
	suite.Contains(stderr.String(), "Error reading config file")
	suite.Contains(stderr.String(), "yaml: line 1")
}

func (suite *RootTestSuite) TestShould_PrintConfigFile_When_SuccessfullyLoaded() {
	configContent := "concurrency: 1\ninput: ./fake-dir\n"
	suite.Require().NoError(os.WriteFile(suite.configName, []byte(configContent), 0644))

	var stdout, stderr bytes.Buffer
	suite.rootCmd.SetOut(&stdout)
	suite.rootCmd.SetErr(&stderr)

	suite.rootCmd.SetArgs([]string{"dummy"})
	err := suite.rootCmd.Execute()
	suite.Require().NoError(err)
	suite.Empty(stdout.String())

	output := stderr.String()
	suite.Contains(output, "Using config file:")
	suite.Contains(output, suite.configName)
}

func (suite *RootTestSuite) TestShould_NotPrintConfigFile_When_NoConfigFileIsUsed() {
	var stdout, stderr bytes.Buffer
	suite.rootCmd.SetOut(&stdout)
	suite.rootCmd.SetErr(&stderr)

	suite.rootCmd.SetArgs([]string{"dummy", "--input", "./fake-dir"})
	err := suite.rootCmd.Execute()
	suite.Require().NoError(err)
	suite.Empty(stdout.String())

	output := stderr.String()
	suite.NotContains(output, "Using config file:")
}

func (suite *RootTestSuite) captureExecution(stream **os.File) string {
	suite.T().Helper()
	file, err := os.CreateTemp(suite.T().TempDir(), "output-*")
	suite.Require().NoError(err)
	defer file.Close()

	original := *stream
	*stream = file
	defer func() { *stream = original }()

	suite.Require().NoError(Execute())
	_, err = file.Seek(0, io.SeekStart)
	suite.Require().NoError(err)
	output, err := io.ReadAll(file)
	suite.Require().NoError(err)
	return string(output)
}

func (suite *RootTestSuite) TestExecute_ShouldFormatVersionWithVPrefix() {
	oldVersion := Version
	Version = "v2.0.0"
	defer func() { Version = oldVersion }()

	oldArgs := os.Args
	os.Args = []string{"compactify", "--version"}
	defer func() { os.Args = oldArgs }()

	output := suite.captureExecution(&os.Stdout)
	suite.Contains(output, "v2.0.0")
	suite.NotContains(output, "vv2.0.0")
}

func (suite *RootTestSuite) TestPersistentPreRunE_ShouldBypassValidation_ForSpecificCommands() {
	initCmd := &cobra.Command{Use: "init", Run: func(cmd *cobra.Command, args []string) {}}
	suite.rootCmd.AddCommand(initCmd)
	suite.rootCmd.SetArgs([]string{"init"})
	err := suite.rootCmd.Execute()
	suite.NoError(err, "should not require --input for init command")

	suite.rootCmd.SetArgs([]string{"help"})
	err = suite.rootCmd.Execute()
	suite.NoError(err, "should not require --input for help command")

	suite.rootCmd.SetArgs([]string{"--version"})
	err = suite.rootCmd.Execute()
	suite.NoError(err, "should not require --input when --version is used")
}

func TestRootSuite(t *testing.T) {
	suite.Run(t, new(RootTestSuite))
}
