#include <dlfcn.h>
#include <stdint.h>
#include <stdatomic.h>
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

typedef int (*cliproxy_host_call_fn)(void *, const char *, const uint8_t *, size_t, cliproxy_buffer *);
typedef void (*cliproxy_host_free_fn)(void *, size_t);

typedef struct {
    uint32_t abi_version;
    void *host_ctx;
    cliproxy_host_call_fn call;
    cliproxy_host_free_fn free_buffer;
} cliproxy_host_api;

typedef struct {
    uint32_t abi_version;
    cliproxy_plugin_call_fn call;
    cliproxy_plugin_free_fn free_buffer;
    cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

typedef int (*cliproxy_plugin_init_fn)(const cliproxy_host_api *, cliproxy_plugin_api *);

static _Atomic int host_calls = 0;

static int host_call(void *ctx, const char *method, const uint8_t *request, size_t request_len, cliproxy_buffer *response) {
    (void)ctx;
    (void)request;
    (void)request_len;
    const char *payload = NULL;
    if (strcmp(method, "host.auth.list") == 0) {
        payload = "{\"ok\":true,\"result\":{\"files\":[]}}";
    } else {
        payload = "{\"ok\":false,\"error\":{\"code\":\"unsupported\",\"message\":\"unsupported smoke-test callback\"}}";
    }
    size_t len = strlen(payload);
    response->ptr = malloc(len);
    if (response->ptr == NULL) {
        response->len = 0;
        return 1;
    }
    memcpy(response->ptr, payload, len);
    response->len = len;
    atomic_fetch_add(&host_calls, 1);
    return 0;
}

static void host_free(void *ptr, size_t len) {
    (void)len;
    free(ptr);
}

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
    cliproxy_host_api host = {.abi_version = 1, .host_ctx = NULL, .call = host_call, .free_buffer = host_free};
    cliproxy_plugin_api api = {0};
    if (init(&host, &api) != 0 || api.abi_version != 1 || api.call == NULL || api.free_buffer == NULL || api.shutdown == NULL) {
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
    failed |= call_and_expect(&api, "management.handle",
                              "{\"Method\":\"POST\",\"Path\":\"/plugins/cpa-usage-statistics/cycles/refresh\"}",
                              "\"ok\":true", NULL);
    if (atomic_load(&host_calls) == 0) {
        fprintf(stderr, "plugin did not invoke host callback\n");
        failed = 1;
    }
    api.shutdown();
    dlclose(handle);
    remove("/tmp/cpa-usage-statistics-abi.db");
    remove("/tmp/cpa-usage-statistics-abi-prices.json");
    if (failed == 0) {
        puts("ABI smoke test passed");
    }
    return failed;
}
