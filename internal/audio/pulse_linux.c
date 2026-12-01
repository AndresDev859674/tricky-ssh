#include "internal.h"

#if TS_HAVE_PULSE

#include <dlfcn.h>
#include <errno.h>
#include <pulse/pulseaudio.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static pthread_once_t pulse_once = PTHREAD_ONCE_INIT;
static void *pulse_handle;
static char pulse_error[TS_ERR_LEN];

static __typeof__(&pa_mainloop_new) p_pa_mainloop_new;
static __typeof__(&pa_mainloop_free) p_pa_mainloop_free;
static __typeof__(&pa_mainloop_get_api) p_pa_mainloop_get_api;
static __typeof__(&pa_mainloop_run) p_pa_mainloop_run;
static __typeof__(&pa_mainloop_quit) p_pa_mainloop_quit;
static __typeof__(&pa_context_new) p_pa_context_new;
static __typeof__(&pa_context_unref) p_pa_context_unref;
static __typeof__(&pa_context_set_state_callback) p_pa_context_set_state_callback;
static __typeof__(&pa_context_connect) p_pa_context_connect;
static __typeof__(&pa_context_disconnect) p_pa_context_disconnect;
static __typeof__(&pa_context_get_state) p_pa_context_get_state;
static __typeof__(&pa_context_errno) p_pa_context_errno;
static __typeof__(&pa_context_get_server_info) p_pa_context_get_server_info;
static __typeof__(&pa_strerror) p_pa_strerror;
static __typeof__(&pa_stream_new) p_pa_stream_new;
static __typeof__(&pa_stream_unref) p_pa_stream_unref;
static __typeof__(&pa_stream_disconnect) p_pa_stream_disconnect;
static __typeof__(&pa_stream_set_read_callback) p_pa_stream_set_read_callback;
static __typeof__(&pa_stream_set_state_callback) p_pa_stream_set_state_callback;
static __typeof__(&pa_stream_connect_record) p_pa_stream_connect_record;
static __typeof__(&pa_stream_get_state) p_pa_stream_get_state;
static __typeof__(&pa_stream_peek) p_pa_stream_peek;
static __typeof__(&pa_stream_drop) p_pa_stream_drop;
static __typeof__(&pa_stream_get_context) p_pa_stream_get_context;

#define pa_mainloop_new p_pa_mainloop_new
#define pa_mainloop_free p_pa_mainloop_free
#define pa_mainloop_get_api p_pa_mainloop_get_api
#define pa_mainloop_run p_pa_mainloop_run
#define pa_mainloop_quit p_pa_mainloop_quit
#define pa_context_new p_pa_context_new
#define pa_context_unref p_pa_context_unref
#define pa_context_set_state_callback p_pa_context_set_state_callback
#define pa_context_connect p_pa_context_connect
#define pa_context_disconnect p_pa_context_disconnect
#define pa_context_get_state p_pa_context_get_state
#define pa_context_errno p_pa_context_errno
#define pa_context_get_server_info p_pa_context_get_server_info
#define pa_strerror p_pa_strerror
#define pa_stream_new p_pa_stream_new
#define pa_stream_unref p_pa_stream_unref
#define pa_stream_disconnect p_pa_stream_disconnect
#define pa_stream_set_read_callback p_pa_stream_set_read_callback
#define pa_stream_set_state_callback p_pa_stream_set_state_callback
#define pa_stream_connect_record p_pa_stream_connect_record
#define pa_stream_get_state p_pa_stream_get_state
#define pa_stream_peek p_pa_stream_peek
#define pa_stream_drop p_pa_stream_drop
#define pa_stream_get_context p_pa_stream_get_context

static void load_pulse_once(void) {
    static const char *names[] = {
        "libpulse.so.0",
        "libpulse.so",
        "libpulse.0.dylib",
        "libpulse.dylib",
        NULL,
    };
    pulse_handle = ts_dlopen_any(names);
    if (!pulse_handle) {
        snprintf(pulse_error, sizeof(pulse_error), "libpulse is not installed");
        return;
    }
    int missing = 0;
    TS_LOAD(pulse_handle, p_pa_mainloop_new, "pa_mainloop_new");
    TS_LOAD(pulse_handle, p_pa_mainloop_free, "pa_mainloop_free");
    TS_LOAD(pulse_handle, p_pa_mainloop_get_api, "pa_mainloop_get_api");
    TS_LOAD(pulse_handle, p_pa_mainloop_run, "pa_mainloop_run");
    TS_LOAD(pulse_handle, p_pa_mainloop_quit, "pa_mainloop_quit");
    TS_LOAD(pulse_handle, p_pa_context_new, "pa_context_new");
    TS_LOAD(pulse_handle, p_pa_context_unref, "pa_context_unref");
    TS_LOAD(pulse_handle, p_pa_context_set_state_callback, "pa_context_set_state_callback");
    TS_LOAD(pulse_handle, p_pa_context_connect, "pa_context_connect");
    TS_LOAD(pulse_handle, p_pa_context_disconnect, "pa_context_disconnect");
    TS_LOAD(pulse_handle, p_pa_context_get_state, "pa_context_get_state");
    TS_LOAD(pulse_handle, p_pa_context_errno, "pa_context_errno");
    TS_LOAD(pulse_handle, p_pa_context_get_server_info, "pa_context_get_server_info");
    TS_LOAD(pulse_handle, p_pa_strerror, "pa_strerror");
    TS_LOAD(pulse_handle, p_pa_stream_new, "pa_stream_new");
    TS_LOAD(pulse_handle, p_pa_stream_unref, "pa_stream_unref");
    TS_LOAD(pulse_handle, p_pa_stream_disconnect, "pa_stream_disconnect");
    TS_LOAD(pulse_handle, p_pa_stream_set_read_callback, "pa_stream_set_read_callback");
    TS_LOAD(pulse_handle, p_pa_stream_set_state_callback, "pa_stream_set_state_callback");
    TS_LOAD(pulse_handle, p_pa_stream_connect_record, "pa_stream_connect_record");
    TS_LOAD(pulse_handle, p_pa_stream_get_state, "pa_stream_get_state");
    TS_LOAD(pulse_handle, p_pa_stream_peek, "pa_stream_peek");
    TS_LOAD(pulse_handle, p_pa_stream_drop, "pa_stream_drop");
    TS_LOAD(pulse_handle, p_pa_stream_get_context, "pa_stream_get_context");
    if (missing) {
        dlclose(pulse_handle);
        pulse_handle = NULL;
        snprintf(pulse_error, sizeof(pulse_error), "libpulse is missing required symbols");
    }
}

static int ensure_pulse(char *err, size_t errlen) {
    pthread_once(&pulse_once, load_pulse_once);
    if (!pulse_handle) {
        ts_set_error(err, errlen, "%s", pulse_error[0] ? pulse_error : "libpulse could not be loaded");
        return -1;
    }
    return 0;
}

typedef struct {
    ts_audio *a;
    pa_mainloop *ml;
    pa_context *ctx;
    pa_stream *stream;
    pthread_t thread;
    int thread_started;
    pthread_mutex_t lock;
    pthread_cond_t cond;
    int state; /* 0 starting, 1 ready, -1 failed */
    char error[TS_ERR_LEN];
    char device[256];
} pulse_state;

static void set_state(pulse_state *st, int state, const char *error) {
    pthread_mutex_lock(&st->lock);
    if (state != 0 || st->state == 0) {
        st->state = state;
    }
    if (error && *error) {
        snprintf(st->error, sizeof(st->error), "%s", error);
    }
    pthread_cond_broadcast(&st->cond);
    pthread_mutex_unlock(&st->lock);
}

static void read_cb(pa_stream *stream, size_t nbytes, void *userdata) {
    pulse_state *st = userdata;
    const void *data = NULL;
    size_t bytes = nbytes;
    if (pa_stream_peek(stream, &data, &bytes) < 0) {
        return;
    }
    if (data && bytes >= sizeof(int16_t)) {
        ts_ring_push_nb(&st->a->ring, (const int16_t *)data, bytes / sizeof(int16_t));
    }
    if (bytes > 0) {
        pa_stream_drop(stream);
    }
}

static void stream_state_cb(pa_stream *stream, void *userdata) {
    pulse_state *st = userdata;
    switch (pa_stream_get_state(stream)) {
    case PA_STREAM_READY:
        set_state(st, 1, NULL);
        break;
    case PA_STREAM_FAILED:
        set_state(st, -1, pa_strerror(pa_context_errno(pa_stream_get_context(stream))));
        break;
    case PA_STREAM_TERMINATED:
        set_state(st, -1, "PulseAudio stream terminated");
        break;
    default:
        break;
    }
}

static void create_stream(pulse_state *st, const char *device) {
    pa_sample_spec spec;
    spec.format = PA_SAMPLE_S16LE;
    spec.rate = (uint32_t)st->a->cfg.rate;
    spec.channels = (uint8_t)st->a->cfg.channels;

    st->stream = pa_stream_new(st->ctx, "tricky-ssh audio", &spec, NULL);
    if (!st->stream) {
        set_state(st, -1, "pa_stream_new failed");
        pa_mainloop_quit(st->ml, 0);
        return;
    }
    pa_stream_set_read_callback(st->stream, read_cb, st);
    pa_stream_set_state_callback(st->stream, stream_state_cb, st);

    pa_buffer_attr attr;
    memset(&attr, 0xff, sizeof(attr));
    attr.fragsize = (uint32_t)((st->a->cfg.rate / 50) * st->a->cfg.channels * (int)sizeof(int16_t));
    pa_stream_flags_t flags = PA_STREAM_ADJUST_LATENCY | PA_STREAM_AUTO_TIMING_UPDATE;
    if (pa_stream_connect_record(st->stream, device, &attr, flags) < 0) {
        set_state(st, -1, pa_strerror(pa_context_errno(st->ctx)));
        pa_mainloop_quit(st->ml, 0);
    }
}

static void server_info_cb(pa_context *context, const pa_server_info *info, void *userdata) {
    (void)context;
    pulse_state *st = userdata;
    if (!info || !info->default_sink_name || !*info->default_sink_name) {
        set_state(st, -1, "PulseAudio did not report a default sink");
        pa_mainloop_quit(st->ml, 0);
        return;
    }
    snprintf(st->device, sizeof(st->device), "%s.monitor", info->default_sink_name);
    create_stream(st, st->device);
}

static void context_state_cb(pa_context *context, void *userdata) {
    pulse_state *st = userdata;
    switch (pa_context_get_state(context)) {
    case PA_CONTEXT_READY:
        if (st->a->cfg.device && *st->a->cfg.device) {
            snprintf(st->device, sizeof(st->device), "%s", st->a->cfg.device);
            create_stream(st, st->device);
        } else {
            pa_context_get_server_info(context, server_info_cb, st);
        }
        break;
    case PA_CONTEXT_FAILED:
        set_state(st, -1, pa_strerror(pa_context_errno(context)));
        pa_mainloop_quit(st->ml, 0);
        break;
    case PA_CONTEXT_TERMINATED:
        set_state(st, -1, "PulseAudio connection terminated");
        pa_mainloop_quit(st->ml, 0);
        break;
    default:
        break;
    }
}

static void *pulse_thread(void *arg) {
    pulse_state *st = arg;
    pa_mainloop_run(st->ml, NULL);
    return NULL;
}

static void pulse_cleanup(pulse_state *st) {
    if (!st) {
        return;
    }
    if (st->stream) {
        pa_stream_disconnect(st->stream);
        pa_stream_unref(st->stream);
        st->stream = NULL;
    }
    if (st->ctx) {
        pa_context_disconnect(st->ctx);
        pa_context_unref(st->ctx);
        st->ctx = NULL;
    }
    if (st->ml) {
        pa_mainloop_free(st->ml);
        st->ml = NULL;
    }
    pthread_cond_destroy(&st->cond);
    pthread_mutex_destroy(&st->lock);
    free(st);
}

int ts_pulse_open(ts_audio *a, char *err, size_t errlen) {
    if (ensure_pulse(err, errlen) != 0) {
        return -1;
    }
    pulse_state *st = calloc(1, sizeof(*st));
    if (!st) {
        ts_set_error(err, errlen, "out of memory opening PulseAudio");
        return -1;
    }
    st->a = a;
    pthread_mutex_init(&st->lock, NULL);
    pthread_cond_init(&st->cond, NULL);

    st->ml = pa_mainloop_new();
    if (!st->ml) {
        ts_set_error(err, errlen, "pa_mainloop_new failed");
        pulse_cleanup(st);
        return -1;
    }
    st->ctx = pa_context_new(pa_mainloop_get_api(st->ml), "tricky-ssh");
    if (!st->ctx) {
        ts_set_error(err, errlen, "pa_context_new failed");
        pulse_cleanup(st);
        return -1;
    }
    pa_context_set_state_callback(st->ctx, context_state_cb, st);
    if (pa_context_connect(st->ctx, NULL, PA_CONTEXT_NOFLAGS, NULL) < 0) {
        ts_set_error(err, errlen, "PulseAudio connect failed: %s", pa_strerror(pa_context_errno(st->ctx)));
        pulse_cleanup(st);
        return -1;
    }
    if (pthread_create(&st->thread, NULL, pulse_thread, st) != 0) {
        ts_set_error(err, errlen, "could not start the PulseAudio thread");
        pulse_cleanup(st);
        return -1;
    }
    st->thread_started = 1;

    struct timespec deadline;
    clock_gettime(CLOCK_REALTIME, &deadline);
    deadline.tv_sec += 3;
    pthread_mutex_lock(&st->lock);
    while (st->state == 0) {
        if (pthread_cond_timedwait(&st->cond, &st->lock, &deadline) == ETIMEDOUT) {
            break;
        }
    }
    int state = st->state;
    char message[TS_ERR_LEN];
    snprintf(message, sizeof(message), "%s", st->error);
    pthread_mutex_unlock(&st->lock);

    if (state != 1) {
        if (state == 0) {
            ts_set_error(err, errlen, "PulseAudio capture timed out");
        } else {
            ts_set_error(err, errlen, "%s", message[0] ? message : "PulseAudio capture failed");
        }
        pa_mainloop_quit(st->ml, 0);
        pthread_join(st->thread, NULL);
        st->thread_started = 0;
        pulse_cleanup(st);
        return -1;
    }

    a->backend_state = st;
    a->backend_close = ts_pulse_close;
    snprintf(a->label, sizeof(a->label), "pulse:%s", st->device);
    return 0;
}

void ts_pulse_close(ts_audio *a) {
    pulse_state *st = a->backend_state;
    if (!st) {
        return;
    }
    if (st->ml) {
        pa_mainloop_quit(st->ml, 0);
    }
    if (st->thread_started) {
        pthread_join(st->thread, NULL);
        st->thread_started = 0;
    }
    pulse_cleanup(st);
    a->backend_state = NULL;
}

#else /* !TS_HAVE_PULSE */

int ts_pulse_open(ts_audio *a, char *err, size_t errlen) {
    (void)a;
    ts_set_error(err, errlen,
                 "PulseAudio support was not compiled in (install the PulseAudio development headers and rebuild)");
    return -1;
}

void ts_pulse_close(ts_audio *a) {
    (void)a;
}

#endif
