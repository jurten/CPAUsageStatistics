package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef struct {
	void* ptr;
	size_t len;
} cliproxy_buffer;

typedef int (*cliproxy_host_call_fn)(void*, const char*, const uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_host_free_fn)(void*, size_t);

typedef struct {
	uint32_t abi_version;
	void* host_ctx;
	cliproxy_host_call_fn call;
	cliproxy_host_free_fn free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
	uint32_t abi_version;
	cliproxy_plugin_call_fn call;
	cliproxy_plugin_free_fn free_buffer;
	cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

static int cliproxy_call_host(cliproxy_host_api* api, const char* method, const uint8_t* request, size_t request_len, cliproxy_buffer* response) {
	if (api == NULL || api->call == NULL) {
		return 1;
	}
	return api->call(api->host_ctx, method, request, request_len, response);
}

static void cliproxy_free_host_buffer(cliproxy_host_api* api, void* ptr, size_t len) {
	if (api != NULL && api->free_buffer != NULL && ptr != NULL) {
		api->free_buffer(ptr, len);
	}
}

extern int cliproxyPluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyPluginFree(void*, size_t);
extern void cliproxyPluginShutdown(void);
*/
import "C"

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	core "github.com/Oniokey/CPAUsageStatistics/internal/core"
)

func main() {}

var (
	nativeHostMu  sync.RWMutex
	nativeHostAPI *C.cliproxy_host_api
)

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	if plugin == nil {
		return 1
	}
	nativeHostMu.Lock()
	if host != nil && uint32(host.abi_version) == core.ABIVersion && host.call != nil {
		nativeHostAPI = host
	} else {
		nativeHostAPI = nil
	}
	nativeHostMu.Unlock()
	core.SetHostCaller(callNativeHost)
	plugin.abi_version = C.uint32_t(core.ABIVersion)
	plugin.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	plugin.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	plugin.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, requestLen C.size_t, response *C.cliproxy_buffer) C.int {
	if response != nil {
		response.ptr = nil
		response.len = 0
	}
	if method == nil {
		writeResponse(response, core.MarshalError("invalid_method", "method is required", 0))
		return 1
	}
	var requestBytes []byte
	if request != nil && requestLen > 0 {
		requestBytes = C.GoBytes(unsafe.Pointer(request), C.int(requestLen))
	}
	raw, err := core.Dispatch(C.GoString(method), requestBytes)
	if err != nil {
		writeResponse(response, core.MarshalError("plugin_error", err.Error(), 0))
		return 1
	}
	writeResponse(response, raw)
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, length C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
	_ = length
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {
	core.Shutdown()
	core.SetHostCaller(nil)
	nativeHostMu.Lock()
	nativeHostAPI = nil
	nativeHostMu.Unlock()
}

func callNativeHost(method string, request []byte) ([]byte, error) {
	nativeHostMu.RLock()
	defer nativeHostMu.RUnlock()
	if nativeHostAPI == nil {
		return nil, errors.New("CPA host callback is unavailable")
	}
	cMethod := C.CString(method)
	defer C.free(unsafe.Pointer(cMethod))
	var requestPtr *C.uint8_t
	if len(request) > 0 {
		requestPtr = (*C.uint8_t)(unsafe.Pointer(&request[0]))
	}
	var response C.cliproxy_buffer
	rc := C.cliproxy_call_host(nativeHostAPI, cMethod, requestPtr, C.size_t(len(request)), &response)
	if response.ptr == nil || response.len == 0 {
		if rc != 0 {
			return nil, fmt.Errorf("CPA host callback %s failed: rc=%d", method, int(rc))
		}
		return nil, fmt.Errorf("CPA host callback %s returned an empty response", method)
	}
	defer C.cliproxy_free_host_buffer(nativeHostAPI, response.ptr, response.len)
	raw := C.GoBytes(response.ptr, C.int(response.len))
	if rc != 0 {
		return raw, fmt.Errorf("CPA host callback %s failed: rc=%d", method, int(rc))
	}
	return raw, nil
}

func writeResponse(response *C.cliproxy_buffer, raw []byte) {
	if response == nil || len(raw) == 0 {
		return
	}
	ptr := C.CBytes(raw)
	if ptr == nil {
		return
	}
	response.ptr = ptr
	response.len = C.size_t(len(raw))
}
