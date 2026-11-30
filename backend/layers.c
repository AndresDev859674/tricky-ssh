#include "layers.h"

#include <stdio.h>
#include <string.h>

static const char *TS_HARDENED_CONFIG =
    "UsePAM yes\n"
    "PasswordAuthentication no\n"
    "KbdInteractiveAuthentication no\n"
    "PermitRootLogin no\n";

int ts_validate_password(const char *pw, size_t len) {
    (void)pw;
    if (len > TS_MAX_PASSWORD_BYTES) {
        return -1;
    }
    return 0;
}

const char *ts_hardened_sshd_config(void) {
    return TS_HARDENED_CONFIG;
}

int ts_write_hardened_sshd_config(const char *path) {
    FILE *f;
    size_t n;
    size_t expected;

    if (path == NULL || path[0] == '\0') {
        return -1;
    }
    f = fopen(path, "wb");
    if (f == NULL) {
        return -1;
    }
    expected = strlen(TS_HARDENED_CONFIG);
    n = fwrite(TS_HARDENED_CONFIG, 1, expected, f);
    if (fclose(f) != 0) {
        return -1;
    }
    if (n != expected) {
        return -1;
    }
    return 0;
}
