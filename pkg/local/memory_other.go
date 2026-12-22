//go:build !darwin && !linux && !windows

package local

func physicalMemory() int64 {
	return 0
}
