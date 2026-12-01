#include "internal.h"

#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

void ts_set_error(char *err, size_t errlen, const char *fmt, ...) {
    if (!err || errlen == 0) {
        return;
    }
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(err, errlen, fmt, ap);
    va_end(ap);
}

void ts_log(const char *fmt, ...) {
    const char *debug = getenv("TRICKY_DEBUG");
    if (debug && strcmp(debug, "0") == 0) {
        return;
    }
    va_list ap;
    va_start(ap, fmt);
    fputs("[audio] ", stderr);
    vfprintf(stderr, fmt, ap);
    fputc('\n', stderr);
    va_end(ap);
}
