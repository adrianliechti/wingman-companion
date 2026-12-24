//go:build !darwin && !linux && !windows

package server

func freeSpace(string) int64 { return -1 }
