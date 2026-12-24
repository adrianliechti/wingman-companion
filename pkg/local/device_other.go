//go:build !cgo || kerneltest || (!darwin && !(linux && cuda))

package local

func probeGPU() *GPU { return nil }
