package parakeet

/*
#include <ggml-backend.h>
static int steno_has_gpu_device(void) {
    size_t n = ggml_backend_dev_count();
    for (size_t i = 0; i < n; i++) {
        enum ggml_backend_dev_type t = ggml_backend_dev_type(ggml_backend_dev_get(i));
        if (t == GGML_BACKEND_DEVICE_TYPE_GPU || t == GGML_BACKEND_DEVICE_TYPE_IGPU) {
            return 1;
        }
    }
    return 0;
}
*/
import "C"

// HasGPU reports whether ggml currently exposes a Vulkan/GPU device. Used
// to choose GPU/CPU defaults without trying to load the whole model.
func HasGPU() bool { return C.steno_has_gpu_device() != 0 }
