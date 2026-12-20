package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"time"

	"github.com/felipesimis/go-compactify-cli/internal/filesystem"
	"github.com/felipesimis/go-compactify-cli/internal/image"
	"github.com/felipesimis/go-compactify-cli/internal/processing"
	"github.com/felipesimis/go-compactify-cli/internal/ui"
	"github.com/felipesimis/go-compactify-cli/internal/utils"
	"github.com/felipesimis/go-compactify-cli/pkg/progress"
)

const (
	bytesInMb = 1024 * 1024
)

var bufferPool = sync.Pool{
	New: func() interface{} {
		buf := bytes.NewBuffer(make([]byte, 0, 5*bytesInMb))
		return buf
	},
}

type OutputPathModifier interface {
	ModifyOutputPath(relPath, outputDir string) string
}

type OperationConfig struct {
	Ctx                context.Context
	FileSystem         filesystem.FileSystem
	Out                io.Writer
	OutputSuffix       string
	ProgressBarMessage string
	ProcessorFunc      func(ctx context.Context, task processing.FileTask, stats *utils.ImageProcessingStats) error
}

func RunOperation(app AppConfig, config OperationConfig) error {
	if config.Ctx == nil {
		config.Ctx = context.Background()
	}
	if app.DryRun {
		config.FileSystem = filesystem.NewDryRunFileSystem(config.FileSystem)
		fmt.Fprintln(config.Out, ui.Warn("DRY-RUN MODE: No files will be modified or created on disk."))
	}

	outputRootDir, err := resolveRootOutputDir(app, config)
	if err != nil {
		return err
	}

	if app.Recursive {
		fmt.Fprintln(config.Out, ui.Info(fmt.Sprintf("Analyzing directories recursively in %s ...", app.InputDir)))
	} else {
		fmt.Fprintln(config.Out, ui.Info(fmt.Sprintf("Analyzing files in %s ...", app.InputDir)))
	}

	files, err := processing.DiscoverAndPrepare(config.FileSystem, app.InputDir, outputRootDir, app.Recursive)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		fmt.Fprintln(config.Out, ui.Warn(fmt.Sprintf("No files found in directory: %s", app.InputDir)))
		return nil
	}

	stats := &utils.ImageProcessingStats{}
	resultBuilder := utils.NewResultBuilder(utils.RealTimeProvider{})
	progressBar := progress.NewProgressBar(config.Out, len(files), app.Concurrency, config.ProgressBarMessage)

	wrappedProcessor := func(task processing.FileTask) error {
		err := config.ProcessorFunc(config.Ctx, task, stats)
		if cause := config.Ctx.Err(); cause != nil && errors.Is(err, cause) {
			return nil
		}
		return err
	}
	fileBatchConfig := processing.FileBatchConfig{
		Files:       files,
		FS:          config.FileSystem,
		InputDir:    app.InputDir,
		OutputDir:   outputRootDir,
		ProgressBar: progressBar,
		Handler:     wrappedProcessor,
		Concurrency: app.Concurrency,
	}
	processErrors := processing.RunFileBatchContext(config.Ctx, fileBatchConfig)
	cancelErr := config.Ctx.Err()
	if cancelErr == nil {
		progressBar.Finish()
	} else {
		fmt.Fprintln(config.Out)
	}
	totalImages := uint32(len(files))
	resultBuilder.SetTotalImages(totalImages).
		SetSkippedImages(stats.SkippedImages.Load()).
		SetProcessedImages(stats.ProcessedImages.Load()).
		SetOutputDirectory(outputRootDir).
		SetOriginalBytes(stats.InitialSize.Load()).
		SetProcessedBytes(stats.FinalSize.Load()).
		SetErrors(processErrors)
	result := resultBuilder.Build()
	if cancelErr != nil {
		finished := result.ProcessedImages + result.SkippedImages + uint32(len(processErrors))
		if finished < totalImages {
			result.CancelledImages = totalImages - finished
		}
	}
	fmt.Fprintln(config.Out, RenderProcessSummary(result))

	if cancelErr != nil {
		return cancelErr
	}
	if len(processErrors) > 0 {
		return fmt.Errorf("processing failed for %d of %d files", len(processErrors), totalImages)
	}
	return nil
}

func HandleImageProcessing(
	ctx context.Context,
	task processing.FileTask,
	stats *utils.ImageProcessingStats,
	processorFactory image.ProcessorFactory,
	appConfig AppConfig,
	modifier OutputPathModifier,
	opts ...image.ProcessOption,
) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	outputPath := resolveImageDestination(task.File, task.OutputDir, modifier)

	if info, err := task.FS.Stat(outputPath); err == nil {
		if info.IsDir {
			return fmt.Errorf("cannot write image: destination path '%s' is a directory", outputPath)
		}
		if info.Size > 0 {
			stats.SkippedImages.Add(1)
			return nil
		}
	}

	buf := bufferPool.Get().(*bytes.Buffer)
	buf.Reset()
	buf.Grow(int(task.File.Size))
	defer func() {
		if buf.Cap() <= 30*bytesInMb {
			bufferPool.Put(buf)
		}
	}()

	file, err := task.FS.OpenFile(task.File.Path)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = io.Copy(buf, file)
	if err != nil {
		return err
	}

	imgBytes := buf.Bytes()

	finalOpts := append([]image.ProcessOption{}, opts...)
	finalOpts = append(finalOpts, buildAppOptions(appConfig)...)

	processor := processorFactory(imgBytes)
	newImg, err := processor.Process(finalOpts...)
	if err != nil {
		return err
	}

	destDir := filepath.Dir(outputPath)
	if err := task.FS.CreateDir(destDir); err != nil {
		return err
	}

	err = task.FS.WriteFile(outputPath, newImg)
	if err != nil {
		return err
	}

	stats.InitialSize.Add(uint64(len(imgBytes)))
	stats.FinalSize.Add(uint64(len(newImg)))
	stats.ProcessedImages.Add(1)
	return nil
}

func buildAppOptions(appConfig AppConfig) []image.ProcessOption {
	var opts []image.ProcessOption
	if appConfig.StripMetadata {
		opts = append(opts, image.WithStripMetadata())
	}
	if appConfig.Quality > 0 {
		opts = append(opts, image.WithQuality(appConfig.Quality))
	}
	return opts
}

func resolveRootOutputDir(appConfig AppConfig, config OperationConfig) (string, error) {
	if appConfig.OutputDir != "" {
		if err := config.FileSystem.CreateDir(appConfig.OutputDir); err != nil {
			return "", err
		}
		return appConfig.OutputDir, nil
	}
	return config.FileSystem.CreateSiblingDir(appConfig.InputDir, config.OutputSuffix)
}

func resolveImageDestination(file filesystem.FileInfo, outputDir string, modifier OutputPathModifier) string {
	relPath := file.RelPath
	if relPath == "" {
		relPath = filepath.Base(file.Path)
	}

	if modifier != nil {
		return modifier.ModifyOutputPath(relPath, outputDir)
	}

	return utils.BuildOutputPath(outputDir, relPath)
}

func RenderProcessSummary(r *utils.Result) string {
	items := []ui.Item{
		{Label: "Time", Value: r.ElapsedTime.Round(time.Millisecond).String()},
		{Label: "Total", Value: fmt.Sprintf("%d images", r.TotalImages)},
	}

	if r.SkippedImages > 0 {
		items = append(items, ui.Item{
			Label: "Skipped",
			Value: fmt.Sprintf("%d", r.SkippedImages),
		})
	}

	if len(r.Errors) > 0 {
		items = append(items, ui.Item{Label: "Failed", Value: fmt.Sprint(len(r.Errors))})
	}
	if r.CancelledImages > 0 {
		items = append(items, ui.Item{Label: "Cancelled", Value: fmt.Sprint(r.CancelledImages)})
	}

	left := ui.Panel{
		Title: "OPERATION",
		Items: append(items, ui.Item{
			Label: "Processed",
			Value: fmt.Sprintf("%d", r.ProcessedImages),
		}),
	}

	toMB := func(b int64) float64 { return float64(b) / bytesInMb }
	reduction := "N/A"
	if r.OriginalBytes > 0 {
		reduction = fmt.Sprintf("%.2f%%", r.ReductionRatio)
	}
	right := ui.Panel{
		Title: "IMPACT",
		Items: []ui.Item{
			{Label: "Original", Value: fmt.Sprintf("%.2f MB", toMB(r.OriginalBytes)), IsHighlighted: false},
			{Label: "After", Value: fmt.Sprintf("%.2f MB", toMB(r.ProcessedBytes)), IsHighlighted: false},
			{Label: "", Value: ""},
			{Label: "Saved", Value: fmt.Sprintf("%.2f MB", toMB(r.SavedBytes)), IsHighlighted: true},
			{Label: "Reduction", Value: reduction, IsHighlighted: r.OriginalBytes > 0},
		},
	}

	dashboard := ui.RenderDashboard(left, right, "OUTPUT DIRECTORY", fmt.Sprintf("📂 %s", r.OutputDirectory))
	errors := ui.RenderErrorList(r.Errors)

	return "\n" + dashboard + errors + "\n"
}
