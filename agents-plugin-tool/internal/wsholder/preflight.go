package wsholder

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// RegisterGoHolderPreflight installs the Go holder namespace preflight from
// internal/holderhub. Wsdashboard cannot import holderhub directly because
// holderhub's package tests import wsdashboard; an unregistered hook fails
// closed.
func RegisterGoHolderPreflight(fn func(context.Context, string) error) {
	goHolderPreflight = fn
}

var goHolderPreflight func(context.Context, string) error

// PreflightGoHolders runs the registered Go holder namespace preflight over
// the dashboard state directory. It fails closed when no implementation is
// registered.
func PreflightGoHolders(ctx context.Context, stateDir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if goHolderPreflight == nil {
		return errors.New("wsholder: Go holder preflight is not registered")
	}
	return goHolderPreflight(ctx, stateDir)
}

// PreflightLegacyHolders verifies that no retained legacy Python holder
// descriptor or holder directory exists under stateDir. It is strictly
// read-only: it never scans, attaches, or removes descriptors, because
// attaching to a Python holder displaces its original owner. Staged scripts
// under <stateDir>/holders/bin are ignored.
func PreflightLegacyHolders(ctx context.Context, stateDir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if stateDir == "" {
		return errors.New("wsholder: preflight requires a dashboard directory")
	}
	return PreflightLegacyHoldersDir(ctx, filepath.Join(stateDir, DirName))
}

// PreflightLegacyHoldersDir is PreflightLegacyHolders over an explicit
// holders directory. Any descriptor, holder directory, unexpected entry, or
// namespace uncertainty refuses without reading a descriptor or attaching.
func PreflightLegacyHoldersDir(ctx context.Context, holdersDir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if holdersDir == "" {
		return errors.New("wsholder: preflight requires a holders directory")
	}
	info, err := os.Lstat(holdersDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("wsholder: legacy holders namespace is unreadable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("wsholder: legacy holders namespace is unsafe: symbolic link")
	}
	if !info.IsDir() {
		return errors.New("wsholder: legacy holders namespace is unreadable: not a directory")
	}
	if err := checkLegacyHoldersEmpty(ctx, holdersDir); err != nil {
		return err
	}
	// Recheck after the census so a racing descriptor or holder directory
	// cannot be missed between an empty read and completion.
	return checkLegacyHoldersEmpty(ctx, holdersDir)
}

func checkLegacyHoldersEmpty(ctx context.Context, holdersDir string) error {
	entries, err := os.ReadDir(holdersDir)
	if err != nil {
		return fmt.Errorf("wsholder: legacy holders namespace is unreadable: %w", err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		// Staged scripts are inert and explicitly ignored by cutover.
		if name == scriptDirName {
			continue
		}
		path := filepath.Join(holdersDir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("wsholder: legacy holder entry is unreadable: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("wsholder: legacy holder entry is unsafe: symbolic link")
		}
		if info.IsDir() {
			return errors.New("wsholder: legacy holder directory remains; a Python holder may still run")
		}
		if !info.Mode().IsRegular() {
			return errors.New("wsholder: legacy holder namespace has an unexpected entry")
		}
		return errors.New("wsholder: legacy holder descriptor remains; a Python holder may still run")
	}
	return nil
}
