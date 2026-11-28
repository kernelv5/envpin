//go:build !linux && !darwin && !windows

package service

import "github.com/kernelv5/envpin/internal/config"

func preflightAuto(system, dryRun bool) error { return Preflight(system, dryRun) }

func installAuto(o Options) error { return Install(o) }

func registeredArgs() []string { return nil }

func query() State { return State{} }

func start(*config.Server) error { return ErrNotInstalled }

func stop(*config.Server) error { return ErrNotInstalled }

func uninstall(*config.Server) error { return ErrNotInstalled }
