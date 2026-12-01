#ifndef TRICKY_SSH_AUDIO_INTERNAL_H
#define TRICKY_SSH_AUDIO_INTERNAL_H

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif

#include "audio.h"
#include "backend_features.h"

#include <pthread.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stddef.h>

#define TS_ERR_LEN 512
#define TS_LABEL_LEN 320

typedef struct ts_ring {
    int16_t *data;
    size_t capacity; /* samples, not frames */
    size_t read;
    size_t write;
    size_t used;
    int stopped;
    pthread_mutex_t lock;
    pthread_cond_t not_empty;
    pthread_cond_t not_full;
} ts_ring;

typedef struct ts_encoder ts_encoder;

struct ts_audio {
    ts_audio_config cfg;
    char label[TS_LABEL_LEN];

    int fd_write;
    int fd_read;

    ts_ring ring;
    ts_encoder *enc;
    pthread_t enc_thread;
    int enc_started;
    atomic_int stopping;

    void *backend_state;
    void (*backend_close)(struct ts_audio *a);
};

/* ring_linux.c */
int ts_ring_init(ts_ring *r, size_t capacity);
void ts_ring_destroy(ts_ring *r);
int ts_ring_push(ts_ring *r, const int16_t *samples, size_t count);
size_t ts_ring_push_nb(ts_ring *r, const int16_t *samples, size_t count);
size_t ts_ring_pop(ts_ring *r, int16_t *out, size_t max);
void ts_ring_stop(ts_ring *r);

/* encoder_linux.c */
ts_encoder *ts_encoder_new(int rate, int channels, int bitrate_kbps, double volume,
                           char *err, size_t errlen);
void ts_encoder_free(ts_encoder *e);
int ts_encoder_write(ts_encoder *e, const int16_t *samples, size_t count, int fd);
int ts_encoder_flush(ts_encoder *e, int fd);

/* backend_linux.c */
int ts_backend_open(ts_audio *a, const char *name, char *err, size_t errlen);
void ts_backend_close(ts_audio *a);

/* pipewire_linux.c */
int ts_pipewire_open(ts_audio *a, char *err, size_t errlen);
void ts_pipewire_close(ts_audio *a);

/* pulse_linux.c */
int ts_pulse_open(ts_audio *a, char *err, size_t errlen);
void ts_pulse_close(ts_audio *a);

/* alsa_linux.c */
int ts_alsa_open(ts_audio *a, char *err, size_t errlen);
void ts_alsa_close(ts_audio *a);

/* log_linux.c */
void ts_set_error(char *err, size_t errlen, const char *fmt, ...);
void ts_log(const char *fmt, ...);

/* loader_linux.c */
void *ts_dlopen_any(const char *const *names);
void *ts_dlsym_symbol(void *handle, const char *name);

#define TS_LOAD(handle, ptr, name)                \
    do {                                          \
        (ptr) = (__typeof__(ptr))ts_dlsym_symbol((handle), (name)); \
        if (!(ptr)) {                             \
            missing = 1;                          \
        }                                         \
    } while (0)

#endif
