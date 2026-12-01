#include "internal.h"

#include <dlfcn.h>
#include <errno.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

/*
 * LAME is loaded with dlopen as well. This keeps libmp3lame-dev out of the
 * build requirements; only the runtime library is needed for audio.
 */
typedef struct lame_global_struct lame_global_flags;

static pthread_once_t lame_once = PTHREAD_ONCE_INIT;
static void *lame_handle;
static char lame_error[TS_ERR_LEN];

static lame_global_flags *(*p_lame_init)(void);
static int (*p_lame_close)(lame_global_flags *);
static int (*p_lame_set_in_samplerate)(lame_global_flags *, int);
static int (*p_lame_set_num_channels)(lame_global_flags *, int);
static int (*p_lame_set_brate)(lame_global_flags *, int);
static int (*p_lame_set_quality)(lame_global_flags *, int);
static int (*p_lame_set_mode)(lame_global_flags *, int);
static int (*p_lame_init_params)(lame_global_flags *);
static int (*p_lame_encode_buffer)(lame_global_flags *, const short int[], const short int[],
                                   int, unsigned char *, int);
static int (*p_lame_encode_buffer_interleaved)(lame_global_flags *, short int[], int,
                                               unsigned char *, int);
static int (*p_lame_encode_flush)(lame_global_flags *, unsigned char *, int);

static void load_lame_once(void) {
    static const char *names[] = {
        "libmp3lame.so.0",
        "libmp3lame.so",
        "libmp3lame.0.dylib",
        "libmp3lame.dylib",
        NULL,
    };
    lame_handle = ts_dlopen_any(names);
    if (!lame_handle) {
        snprintf(lame_error, sizeof(lame_error), "libmp3lame is not installed");
        return;
    }
    int missing = 0;
    TS_LOAD(lame_handle, p_lame_init, "lame_init");
    TS_LOAD(lame_handle, p_lame_close, "lame_close");
    TS_LOAD(lame_handle, p_lame_set_in_samplerate, "lame_set_in_samplerate");
    TS_LOAD(lame_handle, p_lame_set_num_channels, "lame_set_num_channels");
    TS_LOAD(lame_handle, p_lame_set_brate, "lame_set_brate");
    TS_LOAD(lame_handle, p_lame_set_quality, "lame_set_quality");
    TS_LOAD(lame_handle, p_lame_set_mode, "lame_set_mode");
    TS_LOAD(lame_handle, p_lame_init_params, "lame_init_params");
    TS_LOAD(lame_handle, p_lame_encode_buffer, "lame_encode_buffer");
    TS_LOAD(lame_handle, p_lame_encode_buffer_interleaved, "lame_encode_buffer_interleaved");
    TS_LOAD(lame_handle, p_lame_encode_flush, "lame_encode_flush");
    if (missing) {
        dlclose(lame_handle);
        lame_handle = NULL;
        snprintf(lame_error, sizeof(lame_error), "libmp3lame is missing required symbols");
    }
}

static int ensure_lame(char *err, size_t errlen) {
    pthread_once(&lame_once, load_lame_once);
    if (!lame_handle) {
        ts_set_error(err, errlen, "%s", lame_error[0] ? lame_error : "libmp3lame could not be loaded");
        return -1;
    }
    return 0;
}

struct ts_encoder {
    lame_global_flags *gfp;
    int channels;
    double volume;
    double envelope;
    int16_t *pcm;
    size_t pcm_cap;
    unsigned char *mp3;
    size_t mp3_cap;
};

static int write_drop(int fd, const unsigned char *data, size_t len) {
    size_t offset = 0;
    while (offset < len) {
        ssize_t n = write(fd, data + offset, len - offset);
        if (n > 0) {
            offset += (size_t)n;
            continue;
        }
        if (n < 0 && errno == EINTR) {
            continue;
        }
        if (n < 0 && (errno == EAGAIN || errno == EWOULDBLOCK)) {
            /* The Go reader is behind. Live audio is more useful than a
             * growing backlog, so drop the rest of this MP3 frame. */
            return 0;
        }
        return -1;
    }
    return 0;
}

ts_encoder *ts_encoder_new(int rate, int channels, int bitrate_kbps, double volume,
                           char *err, size_t errlen) {
    if (rate <= 0 || channels < 1 || channels > 8) {
        ts_set_error(err, errlen, "invalid encoder format (%d Hz, %d channels)", rate, channels);
        return NULL;
    }
    if (ensure_lame(err, errlen) != 0) {
        return NULL;
    }
    ts_encoder *e = calloc(1, sizeof(*e));
    if (!e) {
        ts_set_error(err, errlen, "out of memory creating the MP3 encoder");
        return NULL;
    }
    e->channels = channels;
    e->volume = volume > 0 ? volume : 1.0;
    e->envelope = 1.0;

    e->gfp = p_lame_init();
    if (!e->gfp) {
        ts_set_error(err, errlen, "lame_init failed");
        free(e);
        return NULL;
    }
    p_lame_set_in_samplerate(e->gfp, rate);
    p_lame_set_num_channels(e->gfp, channels);
    p_lame_set_brate(e->gfp, bitrate_kbps < 32 ? 128 : bitrate_kbps);
    p_lame_set_quality(e->gfp, 2);
    p_lame_set_mode(e->gfp, channels == 1 ? 3 /* MONO */ : 1 /* JOINT_STEREO */);
    if (p_lame_init_params(e->gfp) < 0) {
        ts_set_error(err, errlen, "lame_init_params failed");
        p_lame_close(e->gfp);
        free(e);
        return NULL;
    }

    e->pcm_cap = 16384;
    e->pcm = malloc(e->pcm_cap * sizeof(int16_t));
    e->mp3_cap = (size_t)(1.25 * (double)e->pcm_cap) + 7200;
    e->mp3 = malloc(e->mp3_cap);
    if (!e->pcm || !e->mp3) {
        ts_set_error(err, errlen, "out of memory allocating encoder buffers");
        ts_encoder_free(e);
        return NULL;
    }
    return e;
}

void ts_encoder_free(ts_encoder *e) {
    if (!e) {
        return;
    }
    if (e->gfp) {
        p_lame_close(e->gfp);
    }
    free(e->pcm);
    free(e->mp3);
    free(e);
}

static int ensure_capacity(ts_encoder *e, size_t count) {
    if (count <= e->pcm_cap) {
        return 0;
    }
    size_t cap = e->pcm_cap;
    while (cap < count) {
        cap *= 2;
    }
    int16_t *pcm = realloc(e->pcm, cap * sizeof(int16_t));
    if (!pcm) {
        return -1;
    }
    e->pcm = pcm;
    size_t mp3_cap = (size_t)(1.25 * (double)cap) + 7200;
    unsigned char *mp3 = realloc(e->mp3, mp3_cap);
    if (!mp3) {
        return -1;
    }
    e->mp3 = mp3;
    e->pcm_cap = cap;
    e->mp3_cap = mp3_cap;
    return 0;
}

static void apply_gain(ts_encoder *e, const int16_t *in, size_t count) {
    double gain = e->volume;
    double env = e->envelope;
    for (size_t i = 0; i < count; i++) {
        double sample = (double)in[i] / 32768.0;
        double value = sample * gain;
        double peak = fabs(value);
        double target = 1.0;
        if (peak > 0.95) {
            target = 0.95 / peak;
        }
        if (target < env) {
            env = target; /* fast attack */
        } else {
            env += (target - env) * 0.0005; /* ~40 ms release at 44.1 kHz */
        }
        double out = value * env;
        if (out > 0.999) {
            out = 0.999;
        } else if (out < -0.999) {
            out = -0.999;
        }
        e->pcm[i] = (int16_t)lrint(out * 32767.0);
    }
    e->envelope = env;
}

int ts_encoder_write(ts_encoder *e, const int16_t *samples, size_t count, int fd) {
    if (!e || !samples || count == 0) {
        return 0;
    }
    if (ensure_capacity(e, count) != 0) {
        return -1;
    }
    apply_gain(e, samples, count);

    int frames = (int)(count / (size_t)e->channels);
    if (frames <= 0) {
        return 0;
    }
    int encoded;
    if (e->channels == 1) {
        encoded = p_lame_encode_buffer(e->gfp, (const short int *)e->pcm,
                                       (const short int *)e->pcm, frames,
                                       e->mp3, (int)e->mp3_cap);
    } else {
        encoded = p_lame_encode_buffer_interleaved(e->gfp, (short int *)e->pcm, frames,
                                                   e->mp3, (int)e->mp3_cap);
    }
    if (encoded < 0) {
        return -1;
    }
    if (encoded == 0) {
        return 0;
    }
    return write_drop(fd, e->mp3, (size_t)encoded);
}

int ts_encoder_flush(ts_encoder *e, int fd) {
    if (!e || fd < 0) {
        return 0;
    }
    int encoded = p_lame_encode_flush(e->gfp, e->mp3, (int)e->mp3_cap);
    if (encoded <= 0) {
        return 0;
    }
    return write_drop(fd, e->mp3, (size_t)encoded);
}
