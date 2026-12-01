#include "internal.h"

#include <dlfcn.h>

void *ts_dlopen_any(const char *const *names) {
    if (!names) {
        return NULL;
    }
    for (size_t i = 0; names[i]; i++) {
        void *handle = dlopen(names[i], RTLD_LAZY | RTLD_LOCAL);
        if (handle) {
            return handle;
        }
    }
    return NULL;
}

void *ts_dlsym_symbol(void *handle, const char *name) {
    if (!handle || !name) {
        return NULL;
    }
    dlerror();
    return dlsym(handle, name);
}
