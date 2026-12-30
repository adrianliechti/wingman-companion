//go:build cuda && cgo && !kerneltest

package local

/*
#cgo CFLAGS: -I/usr/local/cuda/include
#cgo LDFLAGS: -lcuda
#include <stddef.h>
#if __has_include(<cuda.h>)
#include <cuda.h>
#endif

static size_t cudaMemory(char *name, int capacity) {
#ifdef CUDA_VERSION
	CUdevice device;
	size_t memory;
	if (cuInit(0) != CUDA_SUCCESS || cuDeviceGet(&device, 0) != CUDA_SUCCESS) return 0;
	cuDeviceGetName(name, capacity, device);
	if (cuDeviceTotalMem(&memory, device) == CUDA_SUCCESS) return memory;
#endif
	return 0;
}
*/
import "C"

func probeGPU() *GPU {
	var name [256]C.char
	memory := C.cudaMemory(&name[0], C.int(len(name)))
	if name[0] == 0 && memory == 0 {
		return nil
	}
	return &GPU{Backend: "cuda", Name: C.GoString(&name[0]), Memory: int64(memory)}
}
