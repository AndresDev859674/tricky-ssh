#include "internal.h"

#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

int ts_audio_native_backends(void) {
    return (TS_HAVE_PIPEWIRE ? TS_AUDIO_BACKEND_PIPEWIRE : 0) |
           (TS_HAVE_PULSE ? TS_AUDIO_BACKEND_PULSE : 0) |
           (TS_HAVE_ALSA ? TS_AUDIO_BACKEND_ALSA : 0);
}

static void *encoder_thread(void *arg) {
    ts_audio *a = arg;

    /* A closed reader must not terminate the process with SIGPIPE. */
    sigset_t set;
    sigemptyset(&set);
    sigaddset(&set, SIGPIPE);
    pthread_sigmask(SIG_BLOCK, &set, NULL);

    size_t cap = 16384;
    int16_t *pcm = malloc(cap * sizeof(int16_t));
    if (!pcm) {
        ts_log("out of memory in the MP3 encoder thread");
        return NULL;
    }

    for (;;) {
        size_t count = ts_ring_pop(&a->ring, pcm, cap);
        if (count == 0) {
            break;
        }
        if (ts_encoder_write(a->enc, pcm, count, a->fd_write) != 0) {
            ts_log("MP3 stream write failed: %s", strerror(errno));
            ts_ring_stop(&a->ring);
            break;
        }
    }
    ts_encoder_flush(a->enc, a->fd_write);
    free(pcm);
    return NULL;
}

static void cleanup(ts_audio *a) {
    if (!a) {
        return;
    }
    if (a->enc) {
        ts_encoder_free(a->enc);
        a->enc = NULL;
    }
    if (a->ring.data) {
        ts_ring_destroy(&a->ring);
    }
    if (a->fd_write >= 0) {
        close(a->fd_write);
        a->fd_write = -1;
    }
    if (a->fd_read >= 0) {
        close(a->fd_read);
        a->fd_read = -1;
    }
    free(a);
}

ts_audio *ts_audio_open(const ts_audio_config *cfg, char *err, size_t errlen) {
    if (err && errlen > 0) {
        err[0] = '\0';
    }
    if (!cfg) {
        ts_set_error(err, errlen, "missing audio configuration");
        return NULL;
    }
    if (cfg->rate <= 0 || cfg->channels <= 0) {
        ts_set_error(err, errlen, "invalid audio format (%d Hz, %d channels)", cfg->rate, cfg->channels);
        return NULL;
    }

    ts_audio *a = calloc(1, sizeof(*a));
    if (!a) {
        ts_set_error(err, errlen, "out of memory creating the audio pipeline");
        return NULL;
    }
    a->cfg = *cfg;
    a->fd_read = -1;
    a->fd_write = -1;
    atomic_init(&a->stopping, 0);

    size_t capacity = (size_t)cfg->rate * (size_t)cfg->channels / 2;
    if (capacity < 8192) {
        capacity = 8192;
    }
    if (ts_ring_init(&a->ring, capacity) != 0) {
        ts_set_error(err, errlen, "could not create the PCM ring buffer");
        cleanup(a);
        return NULL;
    }

    int fds[2];
    if (pipe2(fds, O_CLOEXEC) != 0) {
        ts_set_error(err, errlen, "could not create the audio pipe: %s", strerror(errno));
        cleanup(a);
        return NULL;
    }
    a->fd_read = fds[0];
    a->fd_write = fds[1];
    int flags = fcntl(a->fd_write, F_GETFL, 0);
    if (flags >= 0) {
        fcntl(a->fd_write, F_SETFL, flags | O_NONBLOCK);
    }

    a->enc = ts_encoder_new(cfg->rate, cfg->channels, cfg->bitrate_kbps, cfg->volume, err, errlen);
    if (!a->enc) {
        cleanup(a);
        return NULL;
    }
    if (pthread_create(&a->enc_thread, NULL, encoder_thread, a) != 0) {
        ts_set_error(err, errlen, "could not start the MP3 encoder thread");
        cleanup(a);
        return NULL;
    }
    a->enc_started = 1;

    if (ts_backend_open(a, cfg->backend, err, errlen) != 0) {
        atomic_store(&a->stopping, 1);
        ts_ring_stop(&a->ring);
        pthread_join(a->enc_thread, NULL);
        a->enc_started = 0;
        cleanup(a);
        return NULL;
    }

    ts_log("capture started (%s)", a->label);
    return a;
}

int ts_audio_fd(ts_audio *a) {
    if (!a || a->fd_read < 0) {
        return -1;
    }
    int fd = a->fd_read;
    a->fd_read = -1; /* ownership moves to the caller */
    return fd;
}

const char *ts_audio_label(const ts_audio *a) {
    if (!a) {
        return "";
    }
    return a->label;
}

void ts_audio_close(ts_audio *a) {
    if (!a) {
        return;
    }
    atomic_store(&a->stopping, 1);
    /* Wake a backend that is blocked pushing PCM into a full ring. */
    ts_ring_stop(&a->ring);
    ts_backend_close(a);
    if (a->enc_started) {
        pthread_join(a->enc_thread, NULL);
        a->enc_started = 0;
    }
    cleanup(a);
}
