// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package specwatcher

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bborbe/errors"
	libtime "github.com/bborbe/time"
	"github.com/fsnotify/fsnotify"

	"github.com/bborbe/dark-factory/pkg/generator"
	"github.com/bborbe/dark-factory/pkg/spec"
)

//counterfeiter:generate -o ../../mocks/spec-watcher.go --fake-name SpecWatcher . SpecWatcher

// SpecWatcher watches the specs in-progress directory and triggers generation when a spec appears there.
type SpecWatcher interface {
	Watch(ctx context.Context) error
}

// NewSpecWatcher creates a new SpecWatcher.
// An optional bool can be passed as the 5th argument to enable auto-generation.
// When the optional arg is omitted, auto-generation defaults to false (disabled).
func NewSpecWatcher(
	inProgressDir string,
	generator generator.SpecGenerator,
	debounce time.Duration,
	currentDateTimeGetter libtime.CurrentDateTimeGetter,
	optionalAutoGenerate ...bool,
) SpecWatcher {
	autoGenerate := false
	if len(optionalAutoGenerate) > 0 {
		autoGenerate = optionalAutoGenerate[0]
	}
	return newSpecWatcher(
		inProgressDir, generator, debounce, currentDateTimeGetter, nil, autoGenerate,
	)
}

// NewScopedSpecWatcher creates a SpecWatcher limited to allowedSpecs (spec ids =
// filename stems). An empty allowedSpecs behaves like NewSpecWatcher (no limit).
// The daemon uses this so one agent run only generates for the specs its task
// matched, never unrelated approved specs sharing the repo.
func NewScopedSpecWatcher(
	inProgressDir string,
	generator generator.SpecGenerator,
	debounce time.Duration,
	currentDateTimeGetter libtime.CurrentDateTimeGetter,
	allowedSpecs []string,
	autoGenerate bool,
) SpecWatcher {
	return newSpecWatcher(
		inProgressDir, generator, debounce, currentDateTimeGetter, allowedSpecs, autoGenerate,
	)
}

func newSpecWatcher(
	inProgressDir string,
	generator generator.SpecGenerator,
	debounce time.Duration,
	currentDateTimeGetter libtime.CurrentDateTimeGetter,
	allowedSpecs []string,
	autoGenerate bool,
) *specWatcher {
	return &specWatcher{
		inProgressDir:         inProgressDir,
		generator:             generator,
		debounce:              debounce,
		currentDateTimeGetter: currentDateTimeGetter,
		autoGenerate:          autoGenerate,
		allowedSpecs:          allowedSpecs,
	}
}

// specWatcher implements SpecWatcher.
type specWatcher struct {
	inProgressDir         string
	generator             generator.SpecGenerator
	debounce              time.Duration
	mu                    sync.Mutex
	currentDateTimeGetter libtime.CurrentDateTimeGetter
	autoGenerate          bool
	// allowedSpecs limits generation to these spec ids (filename stems). Empty =
	// process every approved spec. A non-empty scope keeps one agent run from
	// generating/opening PRs for specs its task does not own.
	allowedSpecs []string
}

// Watch starts watching the in-progress directory for new spec files.
func (w *specWatcher) Watch(ctx context.Context) error {
	fsWatcher, err := fsnotify.NewWatcher()
	if err != nil {
		return errors.Wrap(ctx, err, "create watcher")
	}
	defer fsWatcher.Close()

	absInProgressDir := w.getInProgressDir()

	if err := fsWatcher.Add(absInProgressDir); err != nil {
		return errors.Wrap(ctx, err, "add watch path")
	}

	slog.Info("spec watcher started", "dir", absInProgressDir)

	// Scan for specs already present in inProgressDir before entering the event loop.
	w.scanExistingInProgress(ctx, absInProgressDir)

	var debounceMu sync.Mutex
	debounceTimers := make(map[string]*time.Timer)

	for {
		select {
		case <-ctx.Done():
			slog.Info("spec watcher shutting down")
			return nil

		case err, ok := <-fsWatcher.Errors:
			if !ok {
				return errors.Errorf(ctx, "watcher error channel closed")
			}
			slog.Warn("spec watcher error", "error", err)
			continue

		case event, ok := <-fsWatcher.Events:
			if !ok {
				return errors.Errorf(ctx, "watcher events channel closed")
			}
			w.handleWatchEvent(ctx, event, &debounceMu, debounceTimers)
		}
	}
}

// handleWatchEvent processes a file system event with debouncing.
func (w *specWatcher) handleWatchEvent(
	ctx context.Context,
	event fsnotify.Event,
	debounceMu *sync.Mutex,
	debounceTimers map[string]*time.Timer,
) {
	if !strings.HasSuffix(event.Name, ".md") {
		return
	}
	if !event.Has(fsnotify.Create) {
		return
	}

	slog.Debug("spec file event received", "operation", event.Op.String(), "path", event.Name)

	debounceMu.Lock()
	if timer, exists := debounceTimers[event.Name]; exists {
		timer.Stop()
	}

	eventName := event.Name
	debounceTimers[eventName] = time.AfterFunc(w.debounce, func() {
		debounceMu.Lock()
		delete(debounceTimers, eventName)
		debounceMu.Unlock()
		slog.Debug("spec debounce timer fired", "path", eventName)
		w.handleFileEvent(ctx, eventName)
	})
	debounceMu.Unlock()
}

// handleFileEvent triggers generation for a spec file in inProgressDir.
func (w *specWatcher) handleFileEvent(ctx context.Context, specPath string) {
	if !w.specInScope(specPath) {
		slog.Debug("skipping spec — out of scope", "path", specPath)
		return
	}
	sf, err := spec.Load(ctx, specPath, w.currentDateTimeGetter)
	if err != nil {
		slog.Warn("failed to load spec", "path", specPath, "error", err)
		return
	}
	if sf.Frontmatter.Status != string(spec.StatusApproved) {
		slog.Debug(
			"skipping spec — not approved",
			"path",
			specPath,
			"status",
			sf.Frontmatter.Status,
		)
		return
	}

	if !w.autoGenerate {
		slog.Info(
			"spec approved — auto-generation disabled, run /dark-factory:generate-prompts-for-spec <spec-path> manually",
			"path",
			specPath,
		)
		return
	}

	slog.Info("spec file created in in-progress, triggering generation", "path", specPath)

	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.generator.Generate(ctx, specPath); err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			slog.Info("spec generation cancelled", "path", specPath)
		} else {
			slog.Info("spec generation failed", "path", specPath, "error", err)
		}
	}
}

// scanExistingInProgress scans inProgressDir for .md files on startup and triggers
// generation for each. This handles specs that were moved here before the daemon started.
func (w *specWatcher) scanExistingInProgress(ctx context.Context, inProgressDir string) {
	entries, err := os.ReadDir(inProgressDir)
	if err != nil {
		slog.Info(
			"failed to read spec in-progress dir on startup",
			"dir",
			inProgressDir,
			"error",
			err,
		)
		return
	}
	for _, entry := range entries {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		w.handleFileEvent(ctx, filepath.Join(inProgressDir, entry.Name()))
	}
}

// specInScope reports whether the spec at specPath is within the configured
// allowedSpecs set. An empty set means no limit (every spec is in scope).
func (w *specWatcher) specInScope(specPath string) bool {
	if len(w.allowedSpecs) == 0 {
		return true
	}
	id := strings.TrimSuffix(filepath.Base(specPath), ".md")
	for _, allowed := range w.allowedSpecs {
		if allowed == id {
			return true
		}
	}
	return false
}

// getInProgressDir returns the absolute in-progress directory path.
func (w *specWatcher) getInProgressDir() string {
	if !filepath.IsAbs(w.inProgressDir) {
		cwd, err := os.Getwd()
		if err != nil {
			return w.inProgressDir
		}
		return filepath.Join(cwd, w.inProgressDir)
	}
	return w.inProgressDir
}
