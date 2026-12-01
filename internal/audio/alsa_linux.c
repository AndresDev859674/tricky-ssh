#include "internal.h"

#if TS_HAVE_ALSA

#include <alsa/asoundlib.h>
#include <dlfcn.h>
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static pthread_once_t alsa_once = PTHREAD_ONCE_INIT;
static void *alsa_handle;
static char alsa_error[TS_ERR_LEN];

static __typeof__(&snd_pcm_open) p_snd_pcm_open;
static __typeof__(&snd_pcm_close) p_snd_pcm_close;
static __typeof__(&snd_pcm_hw_params_malloc) p_snd_pcm_hw_params_malloc;
static __typeof__(&snd_pcm_hw_params_free) p_snd_pcm_hw_params_free;
static __typeof__(&snd_pcm_hw_params_any) p_snd_pcm_hw_params_any;
static __typeof__(&snd_pcm_hw_params_set_access) p_snd_pcm_hw_params_set_access;
static __typeof__(&snd_pcm_hw_params_set_format) p_snd_pcm_hw_params_set_format;
static __typeof__(&snd_pcm_hw_params_set_channels) p_snd_pcm_hw_params_set_channels;
static __typeof__(&snd_pcm_hw_params_set_rate_near) p_snd_pcm_hw_params_set_rate_near;
static __typeof__(&snd_pcm_hw_params) p_snd_pcm_hw_params;
static __typeof__(&snd_pcm_prepare) p_snd_pcm_prepare;
static __typeof__(&snd_pcm_wait) p_snd_pcm_wait;
static __typeof__(&snd_pcm_readi) p_snd_pcm_readi;
static __typeof__(&snd_pcm_recover) p_snd_pcm_recover;
static __typeof__(&snd_pcm_drop) p_snd_pcm_drop;
static __typeof__(&snd_strerror) p_snd_strerror;

#define snd_pcm_open p_snd_pcm_open
#define snd_pcm_close p_snd_pcm_close
#define snd_pcm_hw_params_malloc p_snd_pcm_hw_params_malloc
#define snd_pcm_hw_params_free p_snd_pcm_hw_params_free
#define snd_pcm_hw_params_any p_snd_pcm_hw_params_any
#define snd_pcm_hw_params_set_access p_snd_pcm_hw_params_set_access
#define snd_pcm_hw_params_set_format p_snd_pcm_hw_params_set_format
#define snd_pcm_hw_params_set_channels p_snd_pcm_hw_params_set_channels
#define snd_pcm_hw_params_set_rate_near p_snd_pcm_hw_params_set_rate_near
#define snd_pcm_hw_params p_snd_pcm_hw_params
#define snd_pcm_prepare p_snd_pcm_prepare
#define snd_pcm_wait p_snd_pcm_wait
#define snd_pcm_readi p_snd_pcm_readi
#define snd_pcm_recover p_snd_pcm_recover
#define snd_pcm_drop p_snd_pcm_drop
#define snd_strerror p_snd_strerror

static void load_alsa_once(void) {
    static const char *names[] = {"libasound.so.2", "libasound.so", NULL};
    alsa_handle = ts_dlopen_any(names);
    if (!alsa_handle) {
        snprintf(alsa_error, sizeof(alsa_error), "libasound is not installed");
        return;
    }
    int missing = 0;
    TS_LOAD(alsa_handle, p_snd_pcm_open, "snd_pcm_open");
    TS_LOAD(alsa_handle, p_snd_pcm_close, "snd_pcm_close");
    TS_LOAD(alsa_handle, p_snd_pcm_hw_params_malloc, "snd_pcm_hw_params_malloc");
    TS_LOAD(alsa_handle, p_snd_pcm_hw_params_free, "snd_pcm_hw_params_free");
    TS_LOAD(alsa_handle, p_snd_pcm_hw_params_any, "snd_pcm_hw_params_any");
    TS_LOAD(alsa_handle, p_snd_pcm_hw_params_set_access, "snd_pcm_hw_params_set_access");
    TS_LOAD(alsa_handle, p_snd_pcm_hw_params_set_format, "snd_pcm_hw_params_set_format");
    TS_LOAD(alsa_handle, p_snd_pcm_hw_params_set_channels, "snd_pcm_hw_params_set_channels");
    TS_LOAD(alsa_handle, p_snd_pcm_hw_params_set_rate_near, "snd_pcm_hw_params_set_rate_near");
    TS_LOAD(alsa_handle, p_snd_pcm_hw_params, "snd_pcm_hw_params");
    TS_LOAD(alsa_handle, p_snd_pcm_prepare, "snd_pcm_prepare");
    TS_LOAD(alsa_handle, p_snd_pcm_wait, "snd_pcm_wait");
    TS_LOAD(alsa_handle, p_snd_pcm_readi, "snd_pcm_readi");
    TS_LOAD(alsa_handle, p_snd_pcm_recover, "snd_pcm_recover");
    TS_LOAD(alsa_handle, p_snd_pcm_drop, "snd_pcm_drop");
    TS_LOAD(alsa_handle, p_snd_strerror, "snd_strerror");
    if (missing) {
        dlclose(alsa_handle);
        alsa_handle = NULL;
        snprintf(alsa_error, sizeof(alsa_error), "libasound is missing required symbols");
    }
}

static int ensure_alsa(char *err, size_t errlen) {
    pthread_once(&alsa_once, load_alsa_once);
    if (!alsa_handle) {
        ts_set_error(err, errlen, "%s", alsa_error[0] ? alsa_error : "libasound could not be loaded");
        return -1;
    }
    return 0;
}

typedef struct {
    ts_audio *a;
    snd_pcm_t *pcm;
    pthread_t thread;
    int started;
} alsa_state;

static void *alsa_thread(void *arg) {
    alsa_state *st = arg;
    ts_audio *a = st->a;
    const size_t frames = 1024;
    const size_t samples = frames * (size_t)a->cfg.channels;
    int16_t *buffer = malloc(samples * sizeof(int16_t));
    if (!buffer) {
        ts_log("out of memory in the ALSA capture thread");
        return NULL;
    }

    while (!atomic_load(&a->stopping)) {
        int ready = snd_pcm_wait(st->pcm, 200);
        if (ready < 0) {
            if (snd_pcm_recover(st->pcm, ready, 1) < 0) {
                break;
            }
            continue;
        }
        if (ready == 0) {
            continue;
        }
        snd_pcm_sframes_t got = snd_pcm_readi(st->pcm, buffer, frames);
        if (got == -EPIPE) {
            snd_pcm_prepare(st->pcm);
            continue;
        }
        if (got < 0) {
            if (snd_pcm_recover(st->pcm, (int)got, 1) < 0) {
                break;
            }
            continue;
        }
        if (got > 0 && ts_ring_push(&a->ring, buffer, (size_t)got * a->cfg.channels) < 0) {
            break;
        }
    }
    free(buffer);
    return NULL;
}

int ts_alsa_open(ts_audio *a, char *err, size_t errlen) {
    if (ensure_alsa(err, errlen) != 0) {
        return -1;
    }
    const char *device = (a->cfg.device && *a->cfg.device) ? a->cfg.device : NULL;
    if (!device) {
        /* ALSA's "default" capture device is usually the microphone. Refuse
         * to guess, since this endpoint is meant for system playback. */
        ts_set_error(err, errlen,
                     "ALSA capture requires TRICKY_AUDIO_DEVICE (for example plughw:0 or a loopback device)");
        return -1;
    }

    alsa_state *st = calloc(1, sizeof(*st));
    if (!st) {
        ts_set_error(err, errlen, "out of memory opening ALSA");
        return -1;
    }
    st->a = a;

    int rc = snd_pcm_open(&st->pcm, device, SND_PCM_STREAM_CAPTURE, 0);
    if (rc < 0) {
        ts_set_error(err, errlen, "ALSA open %s: %s", device, snd_strerror(rc));
        free(st);
        return -1;
    }

    snd_pcm_hw_params_t *params = NULL;
    if ((rc = snd_pcm_hw_params_malloc(&params)) < 0) {
        ts_set_error(err, errlen, "ALSA params %s: %s", device, snd_strerror(rc));
        snd_pcm_close(st->pcm);
        free(st);
        return -1;
    }
    if ((rc = snd_pcm_hw_params_any(st->pcm, params)) < 0 ||
        (rc = snd_pcm_hw_params_set_access(st->pcm, params, SND_PCM_ACCESS_RW_INTERLEAVED)) < 0 ||
        (rc = snd_pcm_hw_params_set_format(st->pcm, params, SND_PCM_FORMAT_S16_LE)) < 0 ||
        (rc = snd_pcm_hw_params_set_channels(st->pcm, params, (unsigned int)a->cfg.channels)) < 0) {
        ts_set_error(err, errlen, "ALSA format %s: %s", device, snd_strerror(rc));
        snd_pcm_hw_params_free(params);
        snd_pcm_close(st->pcm);
        free(st);
        return -1;
    }
    unsigned int rate = (unsigned int)a->cfg.rate;
    if ((rc = snd_pcm_hw_params_set_rate_near(st->pcm, params, &rate, NULL)) < 0 ||
        (rc = snd_pcm_hw_params(st->pcm, params)) < 0) {
        ts_set_error(err, errlen, "ALSA configure %s: %s", device, snd_strerror(rc));
        snd_pcm_hw_params_free(params);
        snd_pcm_close(st->pcm);
        free(st);
        return -1;
    }
    snd_pcm_hw_params_free(params);
    if ((rc = snd_pcm_prepare(st->pcm)) < 0) {
        ts_set_error(err, errlen, "ALSA prepare %s: %s", device, snd_strerror(rc));
        snd_pcm_close(st->pcm);
        free(st);
        return -1;
    }

    if (pthread_create(&st->thread, NULL, alsa_thread, st) != 0) {
        ts_set_error(err, errlen, "could not start the ALSA capture thread");
        snd_pcm_close(st->pcm);
        free(st);
        return -1;
    }
    st->started = 1;
    a->backend_state = st;
    a->backend_close = ts_alsa_close;
    snprintf(a->label, sizeof(a->label), "alsa:%s", device);
    return 0;
}

void ts_alsa_close(ts_audio *a) {
    alsa_state *st = a->backend_state;
    if (!st) {
        return;
    }
    if (st->started) {
        pthread_join(st->thread, NULL);
    }
    if (st->pcm) {
        snd_pcm_drop(st->pcm);
        snd_pcm_close(st->pcm);
    }
    free(st);
    a->backend_state = NULL;
}

#else /* !TS_HAVE_ALSA */

int ts_alsa_open(ts_audio *a, char *err, size_t errlen) {
    (void)a;
    ts_set_error(err, errlen,
                 "ALSA support was not compiled in (install the ALSA development headers and rebuild)");
    return -1;
}

void ts_alsa_close(ts_audio *a) {
    (void)a;
}

#endif
