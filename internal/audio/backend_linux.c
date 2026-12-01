#include "internal.h"

#include <strings.h>

static int open_named(ts_audio *a, const char *name, char *err, size_t errlen) {
    if (strcasecmp(name, "pipewire") == 0 || strcasecmp(name, "pw") == 0) {
        return ts_pipewire_open(a, err, errlen);
    }
    if (strcasecmp(name, "pulse") == 0 || strcasecmp(name, "pulseaudio") == 0 ||
        strcasecmp(name, "pa") == 0) {
        return ts_pulse_open(a, err, errlen);
    }
    if (strcasecmp(name, "alsa") == 0) {
        return ts_alsa_open(a, err, errlen);
    }
    if (strcasecmp(name, "off") == 0 || strcasecmp(name, "none") == 0 ||
        strcasecmp(name, "disabled") == 0) {
        ts_set_error(err, errlen, "audio backend disabled");
        return -1;
    }
    ts_set_error(err, errlen, "unknown audio backend \"%s\"", name);
    return -1;
}

int ts_backend_open(ts_audio *a, const char *name, char *err, size_t errlen) {
    if (!name || !*name || strcasecmp(name, "auto") == 0) {
        /* Prefer the native session managers. ALSA is only a last resort and
         * refuses to guess a device, because "default" is usually the
         * microphone rather than system playback. */
        static const char *order[] = {"pipewire", "pulse", "alsa"};
        char last[TS_ERR_LEN] = "no audio backend available";
        for (size_t i = 0; i < sizeof(order) / sizeof(order[0]); i++) {
            if (open_named(a, order[i], last, sizeof(last)) == 0) {
                return 0;
            }
        }
        ts_set_error(err, errlen, "could not open an audio backend: %s", last);
        return -1;
    }
    return open_named(a, name, err, errlen);
}

void ts_backend_close(ts_audio *a) {
    if (!a) {
        return;
    }
    if (a->backend_close) {
        a->backend_close(a);
        a->backend_close = NULL;
    }
}
