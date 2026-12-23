#include <napi/native_api.h>
#include <stdint.h>
#include <stdlib.h>
#include "libwespeak_core.h"

typedef struct {
    napi_async_work work;
    napi_deferred deferred;
    uint64_t epoch;
    size_t length;
    char *response;
    char request[];
} VoiceWork;

static void execute(napi_env env, void *data) {
    (void)env;
    VoiceWork *task = data;
    task->response = WeSpeakCall(task->request, (int)task->length, task->epoch);
}

static void complete(napi_env env, napi_status status, void *data) {
    VoiceWork *task = data;
    napi_value result;
    if (status == napi_ok && task->response &&
        napi_create_string_utf8(env, task->response, NAPI_AUTO_LENGTH, &result) == napi_ok) {
        napi_resolve_deferred(env, task->deferred, result);
    } else if (napi_get_undefined(env, &result) == napi_ok) {
        napi_reject_deferred(env, task->deferred, result);
    }
    napi_delete_async_work(env, task->work);
    free(task->response);
    free(task);
}

static napi_value call(napi_env env, napi_callback_info info) {
    napi_value arg, name, promise;
    size_t argc = 1, length = 0;
    if (napi_get_cb_info(env, info, &argc, &arg, NULL, NULL) != napi_ok || argc != 1 ||
        napi_get_value_string_utf8(env, arg, NULL, 0, &length) != napi_ok ||
        length == 0 || length > 65536) {
        napi_throw_type_error(env, NULL, "Invalid WeSpeak request");
        return NULL;
    }
    VoiceWork *task = calloc(1, sizeof(*task) + length + 1);
    if (!task) {
        napi_throw_error(env, NULL, "Cannot allocate WeSpeak request");
        return NULL;
    }
    // A queued connect must never start after the ability has gone into the background.
    task->epoch = WeSpeakEpoch();
    if (napi_get_value_string_utf8(env, arg, task->request, length + 1, &task->length) != napi_ok ||
        task->length != length ||
        napi_create_string_utf8(env, "WeSpeak", NAPI_AUTO_LENGTH, &name) != napi_ok ||
        napi_create_promise(env, &task->deferred, &promise) != napi_ok ||
        napi_create_async_work(env, NULL, name, execute, complete, task, &task->work) != napi_ok ||
        napi_queue_async_work(env, task->work) != napi_ok) {
        if (task->work) napi_delete_async_work(env, task->work);
        free(task);
        napi_throw_error(env, NULL, "Cannot schedule WeSpeak request");
        return NULL;
    }
    return promise;
}

static napi_value stop(napi_env env, napi_callback_info info) {
    (void)info;
    WeSpeakStop(); // only cancels work; devices are closed off the UI thread
    napi_value result;
    napi_get_undefined(env, &result);
    return result;
}

static napi_value init(napi_env env, napi_value exports) {
    napi_property_descriptor methods[] = {
        {.utf8name = "call", .method = call, .attributes = napi_default},
        {.utf8name = "stop", .method = stop, .attributes = napi_default}
    };
    if (napi_define_properties(env, exports, 2, methods) != napi_ok) return NULL;
    return exports;
}

NAPI_MODULE_X(wespeak, init, NULL, 0)
