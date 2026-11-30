#ifndef TRICKY_SSH_BACKEND_LAYERS_H
#define TRICKY_SSH_BACKEND_LAYERS_H

#include <stddef.h>

#define TS_MAX_PASSWORD_BYTES 256

int ts_validate_password(const char *pw, size_t len);
const char *ts_hardened_sshd_config(void);
int ts_write_hardened_sshd_config(const char *path);

#endif
