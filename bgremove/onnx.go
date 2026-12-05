//go:build onnx

package bgremove

/*
// On Linux, distributions ship ONNX Runtime with a pkg-config file. On a
// Mac, the build script downloads Microsoft's prebuilt library and passes
// its folders in CGO_CFLAGS and CGO_LDFLAGS, so pkg-config isn't needed.
#cgo linux pkg-config: libonnxruntime
#cgo darwin LDFLAGS: -lonnxruntime
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <onnxruntime_c_api.h>

static const OrtApi *api;
static OrtEnv *env;
static OrtSession *session;
static char *in_name, *out_name;

// Each function returns NULL, or an error message the caller must free.
static char *fail(OrtStatus *st) {
	char *msg = strdup(api->GetErrorMessage(st));
	api->ReleaseStatus(st);
	return msg;
}

static char *sb_load(const void *model, size_t len, int threads) {
	OrtStatus *st;
	OrtSessionOptions *opts;
	OrtAllocator *alloc;

	api = OrtGetApiBase()->GetApi(ORT_API_VERSION);
	if (!api) return strdup("the installed ONNX Runtime is older than the one this was built for");
	if ((st = api->CreateEnv(ORT_LOGGING_LEVEL_WARNING, "stickerbed", &env))) return fail(st);
	if ((st = api->CreateSessionOptions(&opts))) return fail(st);
	// Without its memory pool the runtime returns memory after each run
	// instead of holding several hundred megabytes for the next one.
	if ((st = api->SetIntraOpNumThreads(opts, threads)) || (st = api->DisableCpuMemArena(opts))) {
		api->ReleaseSessionOptions(opts);
		return fail(st);
	}
	st = api->CreateSessionFromArray(env, model, len, opts, &session);
	api->ReleaseSessionOptions(opts);
	if (st) return fail(st);
	if ((st = api->GetAllocatorWithDefaultOptions(&alloc))) return fail(st);
	if ((st = api->SessionGetInputName(session, 0, alloc, &in_name))) return fail(st);
	if ((st = api->SessionGetOutputName(session, 0, alloc, &out_name))) return fail(st);
	return NULL;
}

// sb_run feeds a 1×3×size×size tensor and copies the first output, which
// must hold size×size values, into out.
static char *sb_run(float *in, int size, float *out) {
	OrtStatus *st;
	OrtMemoryInfo *mem;
	OrtValue *input = NULL, *output = NULL;
	OrtTensorTypeAndShapeInfo *info;
	int64_t shape[4] = {1, 3, size, size};
	const char *in_names[] = {in_name}, *out_names[] = {out_name};
	size_t want = (size_t)size * size, n = 0;
	float *data;

	if ((st = api->CreateCpuMemoryInfo(OrtDeviceAllocator, OrtMemTypeDefault, &mem))) return fail(st);
	st = api->CreateTensorWithDataAsOrtValue(mem, in, 3 * want * sizeof(float), shape, 4,
		ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT, &input);
	api->ReleaseMemoryInfo(mem);
	if (st) return fail(st);

	st = api->Run(session, NULL, in_names, (const OrtValue *const *)&input, 1, out_names, 1, &output);
	api->ReleaseValue(input);
	if (st) return fail(st);

	st = api->GetTensorTypeAndShape(output, &info);
	if (!st) {
		st = api->GetTensorShapeElementCount(info, &n);
		api->ReleaseTensorTypeAndShapeInfo(info);
	}
	if (!st) st = api->GetTensorMutableData(output, (void **)&data);
	if (st) {
		api->ReleaseValue(output);
		return fail(st);
	}
	if (n != want) {
		api->ReleaseValue(output);
		return strdup("the model's output has an unexpected size");
	}
	memcpy(out, data, want * sizeof(float));
	api->ReleaseValue(output);
	return NULL;
}
*/
import "C"

import (
	_ "embed"
	"errors"
	"runtime"
	"sync"
	"unsafe"
)

//go:embed u2netp.onnx
var model []byte

var (
	loadOnce sync.Once
	loadErr  error
	// One picture at a time keeps memory use flat however many people
	// upload at once.
	runMu sync.Mutex
)

// goErr turns a C error message into a Go error and frees it.
func goErr(msg *C.char) error {
	if msg == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(msg))
	return errors.New("bgremove: " + C.GoString(msg))
}

// load reads the model on first use, so starting the server stays fast.
func load() error {
	loadOnce.Do(func() {
		threads := min(runtime.NumCPU(), 4)
		loadErr = goErr(C.sb_load(unsafe.Pointer(&model[0]), C.size_t(len(model)), C.int(threads)))
	})
	return loadErr
}

func infer(in []float32) ([]float32, error) {
	if err := load(); err != nil {
		return nil, err
	}
	out := make([]float32, Size*Size)
	runMu.Lock()
	defer runMu.Unlock()
	err := goErr(C.sb_run((*C.float)(unsafe.Pointer(&in[0])), C.int(Size), (*C.float)(unsafe.Pointer(&out[0]))))
	return out, err
}
