#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
    void *ptr;
    size_t len;
} cliproxy_buffer;

typedef int (*cliproxy_plugin_call_fn)(const char *, const uint8_t *, size_t, cliproxy_buffer *);
typedef void (*cliproxy_plugin_free_fn)(void *, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
    uint32_t abi_version;
    void *host_ctx;
    void *call;
    void *free_buffer;
} cliproxy_host_api;

typedef struct {
    uint32_t abi_version;
    cliproxy_plugin_call_fn call;
    cliproxy_plugin_free_fn free_buffer;
    cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

typedef int (*cliproxy_plugin_init_fn)(const cliproxy_host_api *, cliproxy_plugin_api *);

static int call_and_expect(cliproxy_plugin_api *api, const char *method, const char *request, const char *needle, const char *second_needle) {
    cliproxy_buffer response = {0};
    int rc = api->call(method, (const uint8_t *)request, strlen(request), &response);
    if (rc != 0 || response.ptr == NULL || response.len == 0) {
        fprintf(stderr, "%s failed: rc=%d\n", method, rc);
        return 1;
    }
    char *text = calloc(response.len + 1, 1);
    if (text == NULL) {
        api->free_buffer(response.ptr, response.len);
        return 1;
    }
    memcpy(text, response.ptr, response.len);
    api->free_buffer(response.ptr, response.len);
    int failed = strstr(text, needle) == NULL || (second_needle != NULL && strstr(text, second_needle) == NULL);
    if (failed) {
        fprintf(stderr, "%s response did not contain %s%s%s: %s\n", method, needle,
                second_needle == NULL ? "" : " and ", second_needle == NULL ? "" : second_needle, text);
    }
    free(text);
    return failed;
}

int main(int argc, char **argv) {
    if (argc != 2) {
        fprintf(stderr, "usage: %s <plugin-library>\n", argv[0]);
        return 2;
    }
    void *handle = dlopen(argv[1], RTLD_NOW | RTLD_LOCAL);
    if (handle == NULL) {
        fprintf(stderr, "dlopen failed: %s\n", dlerror());
        return 1;
    }
    cliproxy_plugin_init_fn init = (cliproxy_plugin_init_fn)dlsym(handle, "cliproxy_plugin_init");
    if (init == NULL) {
        fprintf(stderr, "missing cliproxy_plugin_init\n");
        dlclose(handle);
        return 1;
    }
    cliproxy_plugin_api api = {0};
    if (init(NULL, &api) != 0 || api.abi_version != 1 || api.call == NULL || api.free_buffer == NULL || api.shutdown == NULL) {
        fprintf(stderr, "invalid plugin function table\n");
        dlclose(handle);
        return 1;
    }
    const char *register_request =
        "{\"config_yaml\":\"ZGF0YV9maWxlOiAvdG1wL2NwYS11c2FnZS1zdGF0aXN0aWNzLWFiaS5kYgpxdWV1ZV9zaXplOiAxMjgKcHJpY2luZzoKICBhdXRvX3N5bmM6IGZhbHNlCiAgY2FjaGVfZmlsZTogL3RtcC9jcGEtdXNhZ2Utc3RhdGlzdGljcy1hYmktcHJpY2VzLmpzb24K\",\"schema_version\":2}";
    const char *usage_request =
        "{\"Provider\":\"codex\",\"Model\":\"gpt-5.6\",\"AuthID\":\"abi-test.json\",\"Generate\":true,\"RequestedAt\":\"2026-08-07T00:00:00Z\",\"Detail\":{\"InputTokens\":100,\"OutputTokens\":20,\"TotalTokens\":120}}";
    int failed = 0;
    failed |= call_and_expect(&api, "plugin.register", register_request,
                              "\"Name\":\"CPA Usage Statistics\"", "\"Name\":\"provider_aliases\"");
    failed |= call_and_expect(&api, "usage.handle", usage_request, "\"ok\":true", NULL);
    api.shutdown();
    dlclose(handle);
    remove("/tmp/cpa-usage-statistics-abi.db");
    remove("/tmp/cpa-usage-statistics-abi-prices.json");
    if (failed == 0) {
        puts("ABI smoke test passed");
    }
    return failed;
}
