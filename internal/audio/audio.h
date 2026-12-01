#ifndef TRICKY_SSH_AUDIO_H
#define TRICKY_SSH_AUDIO_H

#include <stddef.h>

/*
 * Public C API used by the Go supervisor. The capture handle owns the
 * backend, the PCM ring, and the MP3 encoder. The read end of the MP3 pipe is
 * transferred to the caller through ts_audio_fd().
 */

typedef struct {
    const char *backend;   /* auto, pipewire, pulse, alsa, off */
    const char *device;    /* explicit PipeWire target / Pulse source / ALSA device */
    int rate;              /* sample rate in Hz */
    int channels;          /* 1..8 */
    int bitrate_kbps;      /* MP3 bitrate, 32..320 */
    double volume;         /* linear gain applied before the limiter */
} ts_audio_config;

typedef struct ts_audio ts_audio;

/* Bitmask of the native backends that were compiled into this build. */
#define TS_AUDIO_BACKEND_PIPEWIRE 1
#define TS_AUDIO_BACKEND_PULSE 2
#define TS_AUDIO_BACKEND_ALSA 4
int ts_audio_native_backends(void);

ts_audio *ts_audio_open(const ts_audio_config *cfg, char *err, size_t errlen);
int ts_audio_fd(ts_audio *a);
const char *ts_audio_label(const ts_audio *a);
void ts_audio_close(ts_audio *a);

#endif
