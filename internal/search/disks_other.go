//go:build !darwin && !windows

package search

import "os"

func LocalRoots() ([]string, error) { return nil, os.ErrInvalid }
func skipMount(string) bool         { return false }
