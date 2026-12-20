//go:build !darwin && !linux

package local

func physicalMemory() int64 {
	return 0
}
