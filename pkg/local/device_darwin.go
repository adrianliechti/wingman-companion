//go:build cgo && !kerneltest

package local

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Metal -framework Foundation
#import <Metal/Metal.h>

static uint64_t metalMemory(char *name, size_t capacity) {
	@autoreleasepool {
		id<MTLDevice> device = MTLCreateSystemDefaultDevice();
		if (!device) return 0;
		snprintf(name, capacity, "%s", device.name.UTF8String);
		uint64_t limit = device.recommendedMaxWorkingSetSize;
		[device release];
		return limit;
	}
}
*/
import "C"

func probeGPU() *GPU {
	var name [256]C.char
	memory := C.metalMemory(&name[0], C.size_t(len(name)))
	if name[0] == 0 {
		return nil
	}
	return &GPU{Backend: "metal", Name: C.GoString(&name[0]), Memory: int64(memory)}
}
