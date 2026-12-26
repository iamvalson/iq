//go:build !windows

package ui

import "os"

func enableColor(*os.File) bool { return true }
