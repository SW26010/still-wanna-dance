//go:build !windows

package main

import (
	"context"

	"still-wanna-dance/internal/desktop/vrtoast"
)

func runDashboard(context.Context, string, string, *vrtoast.Sender) {}
