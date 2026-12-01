#include "internal.h"

#include <alsa/asoundlib.h>
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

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

    snd_pcm_hw_params_t *params;
    snd_pcm_hw_params_alloca(&params);
    if ((rc = snd_pcm_hw_params_any(st->pcm, params)) < 0 ||
        (rc = snd_pcm_hw_params_set_access(st->pcm, params, SND_PCM_ACCESS_RW_INTERLEAVED)) < 0 ||
        (rc = snd_pcm_hw_params_set_format(st->pcm, params, SND_PCM_FORMAT_S16_LE)) < 0 ||
        (rc = snd_pcm_hw_params_set_channels(st->pcm, params, (unsigned int)a->cfg.channels)) < 0) {
        ts_set_error(err, errlen, "ALSA format %s: %s", device, snd_strerror(rc));
        snd_pcm_close(st->pcm);
        free(st);
        return -1;
    }
    unsigned int rate = (unsigned int)a->cfg.rate;
    if ((rc = snd_pcm_hw_params_set_rate_near(st->pcm, params, &rate, NULL)) < 0 ||
        (rc = snd_pcm_hw_params(st->pcm, params)) < 0) {
        ts_set_error(err, errlen, "ALSA configure %s: %s", device, snd_strerror(rc));
        snd_pcm_close(st->pcm);
        free(st);
        return -1;
    }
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
