#include "internal.h"

#if TS_HAVE_PIPEWIRE

#include <dlfcn.h>
#include <errno.h>
#include <pipewire/pipewire.h>
#include <pthread.h>
#include <spa/param/audio/format-utils.h>
#include <spa/param/audio/raw.h>
#include <spa/pod/builder.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static pthread_once_t pipewire_once = PTHREAD_ONCE_INIT;
static void *pipewire_handle;
static char pipewire_error[TS_ERR_LEN];

static __typeof__(&pw_init) p_pw_init;
static __typeof__(&pw_main_loop_new) p_pw_main_loop_new;
static __typeof__(&pw_main_loop_destroy) p_pw_main_loop_destroy;
static __typeof__(&pw_main_loop_get_loop) p_pw_main_loop_get_loop;
static __typeof__(&pw_main_loop_run) p_pw_main_loop_run;
static __typeof__(&pw_main_loop_quit) p_pw_main_loop_quit;
static __typeof__(&pw_context_new) p_pw_context_new;
static __typeof__(&pw_context_destroy) p_pw_context_destroy;
static __typeof__(&pw_context_connect) p_pw_context_connect;
static __typeof__(&pw_core_disconnect) p_pw_core_disconnect;
static __typeof__(&pw_properties_new) p_pw_properties_new;
static __typeof__(&pw_properties_set) p_pw_properties_set;
static __typeof__(&pw_properties_free) p_pw_properties_free;
static __typeof__(&pw_stream_new) p_pw_stream_new;
static __typeof__(&pw_stream_destroy) p_pw_stream_destroy;
static __typeof__(&pw_stream_add_listener) p_pw_stream_add_listener;
static __typeof__(&pw_stream_connect) p_pw_stream_connect;
static __typeof__(&pw_stream_dequeue_buffer) p_pw_stream_dequeue_buffer;
static __typeof__(&pw_stream_queue_buffer) p_pw_stream_queue_buffer;

#define pw_init p_pw_init
#define pw_main_loop_new p_pw_main_loop_new
#define pw_main_loop_destroy p_pw_main_loop_destroy
#define pw_main_loop_get_loop p_pw_main_loop_get_loop
#define pw_main_loop_run p_pw_main_loop_run
#define pw_main_loop_quit p_pw_main_loop_quit
#define pw_context_new p_pw_context_new
#define pw_context_destroy p_pw_context_destroy
#define pw_context_connect p_pw_context_connect
#define pw_core_disconnect p_pw_core_disconnect
#define pw_properties_new p_pw_properties_new
#define pw_properties_set p_pw_properties_set
#define pw_properties_free p_pw_properties_free
#define pw_stream_new p_pw_stream_new
#define pw_stream_destroy p_pw_stream_destroy
#define pw_stream_add_listener p_pw_stream_add_listener
#define pw_stream_connect p_pw_stream_connect
#define pw_stream_dequeue_buffer p_pw_stream_dequeue_buffer
#define pw_stream_queue_buffer p_pw_stream_queue_buffer

static void load_pipewire_once(void) {
    static const char *names[] = {
        "libpipewire-0.3.so.0",
        "libpipewire-0.3.so",
        "libpipewire-0.3.0.dylib",
        "libpipewire-0.3.dylib",
        NULL,
    };
    pipewire_handle = ts_dlopen_any(names);
    if (!pipewire_handle) {
        snprintf(pipewire_error, sizeof(pipewire_error), "libpipewire-0.3 is not installed");
        return;
    }
    int missing = 0;
    TS_LOAD(pipewire_handle, p_pw_init, "pw_init");
    TS_LOAD(pipewire_handle, p_pw_main_loop_new, "pw_main_loop_new");
    TS_LOAD(pipewire_handle, p_pw_main_loop_destroy, "pw_main_loop_destroy");
    TS_LOAD(pipewire_handle, p_pw_main_loop_get_loop, "pw_main_loop_get_loop");
    TS_LOAD(pipewire_handle, p_pw_main_loop_run, "pw_main_loop_run");
    TS_LOAD(pipewire_handle, p_pw_main_loop_quit, "pw_main_loop_quit");
    TS_LOAD(pipewire_handle, p_pw_context_new, "pw_context_new");
    TS_LOAD(pipewire_handle, p_pw_context_destroy, "pw_context_destroy");
    TS_LOAD(pipewire_handle, p_pw_context_connect, "pw_context_connect");
    TS_LOAD(pipewire_handle, p_pw_core_disconnect, "pw_core_disconnect");
    TS_LOAD(pipewire_handle, p_pw_properties_new, "pw_properties_new");
    TS_LOAD(pipewire_handle, p_pw_properties_set, "pw_properties_set");
    TS_LOAD(pipewire_handle, p_pw_properties_free, "pw_properties_free");
    TS_LOAD(pipewire_handle, p_pw_stream_new, "pw_stream_new");
    TS_LOAD(pipewire_handle, p_pw_stream_destroy, "pw_stream_destroy");
    TS_LOAD(pipewire_handle, p_pw_stream_add_listener, "pw_stream_add_listener");
    TS_LOAD(pipewire_handle, p_pw_stream_connect, "pw_stream_connect");
    TS_LOAD(pipewire_handle, p_pw_stream_dequeue_buffer, "pw_stream_dequeue_buffer");
    TS_LOAD(pipewire_handle, p_pw_stream_queue_buffer, "pw_stream_queue_buffer");
    if (missing) {
        dlclose(pipewire_handle);
        pipewire_handle = NULL;
        snprintf(pipewire_error, sizeof(pipewire_error), "libpipewire-0.3 is missing required symbols");
    }
}

static int ensure_pipewire(char *err, size_t errlen) {
    pthread_once(&pipewire_once, load_pipewire_once);
    if (!pipewire_handle) {
        ts_set_error(err, errlen, "%s", pipewire_error[0] ? pipewire_error : "libpipewire-0.3 could not be loaded");
        return -1;
    }
    return 0;
}

typedef struct {
    ts_audio *a;
    struct pw_main_loop *loop;
    struct pw_context *context;
    struct pw_core *core;
    struct pw_stream *stream;
    struct spa_hook stream_listener;
    pthread_t thread;
    int thread_started;
    pthread_mutex_t lock;
    pthread_cond_t cond;
    int state; /* 0 starting, 1 streaming, -1 failed */
    char error[TS_ERR_LEN];
} pipewire_state;

static void set_state(pipewire_state *st, int state, const char *error) {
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

static void process_cb(void *userdata) {
    pipewire_state *st = userdata;
    struct pw_buffer *buffer = pw_stream_dequeue_buffer(st->stream);
    if (!buffer) {
        return;
    }
    struct spa_buffer *spa = buffer->buffer;
    if (spa->n_datas > 0 && spa->datas[0].data && spa->datas[0].chunk) {
        uint32_t size = spa->datas[0].chunk->size;
        if (size >= sizeof(int16_t)) {
            ts_ring_push_nb(&st->a->ring, (const int16_t *)spa->datas[0].data,
                            size / sizeof(int16_t));
        }
    }
    pw_stream_queue_buffer(st->stream, buffer);
}

static void state_changed_cb(void *userdata, enum pw_stream_state old,
                             enum pw_stream_state state, const char *error) {
    pipewire_state *st = userdata;
    switch (state) {
    case PW_STREAM_STATE_STREAMING:
        set_state(st, 1, NULL);
        break;
    case PW_STREAM_STATE_ERROR:
        set_state(st, -1, error && *error ? error : "PipeWire stream error");
        break;
    case PW_STREAM_STATE_UNCONNECTED:
        if (old == PW_STREAM_STATE_STREAMING || old == PW_STREAM_STATE_PAUSED) {
            set_state(st, -1, "PipeWire stream disconnected");
        }
        break;
    default:
        break;
    }
}

static const struct pw_stream_events stream_events = {
    PW_VERSION_STREAM_EVENTS,
    .state_changed = state_changed_cb,
    .process = process_cb,
};

static void *pipewire_thread(void *arg) {
    pipewire_state *st = arg;
    pw_main_loop_run(st->loop);
    return NULL;
}

static void pipewire_cleanup(pipewire_state *st) {
    if (!st) {
        return;
    }
    if (st->stream) {
        pw_stream_destroy(st->stream);
        st->stream = NULL;
    }
    if (st->core) {
        pw_core_disconnect(st->core);
        st->core = NULL;
    }
    if (st->context) {
        pw_context_destroy(st->context);
        st->context = NULL;
    }
    if (st->loop) {
        pw_main_loop_destroy(st->loop);
        st->loop = NULL;
    }
    pthread_cond_destroy(&st->cond);
    pthread_mutex_destroy(&st->lock);
    free(st);
}

int ts_pipewire_open(ts_audio *a, char *err, size_t errlen) {
    if (ensure_pipewire(err, errlen) != 0) {
        return -1;
    }
    pw_init(NULL, NULL);

    pipewire_state *st = calloc(1, sizeof(*st));
    if (!st) {
        ts_set_error(err, errlen, "out of memory opening PipeWire");
        return -1;
    }
    st->a = a;
    pthread_mutex_init(&st->lock, NULL);
    pthread_cond_init(&st->cond, NULL);

    st->loop = pw_main_loop_new(NULL);
    if (!st->loop) {
        ts_set_error(err, errlen, "pw_main_loop_new failed");
        pipewire_cleanup(st);
        return -1;
    }
    st->context = pw_context_new(pw_main_loop_get_loop(st->loop), NULL, 0);
    if (!st->context) {
        ts_set_error(err, errlen, "pw_context_new failed");
        pipewire_cleanup(st);
        return -1;
    }
    st->core = pw_context_connect(st->context, NULL, 0);
    if (!st->core) {
        ts_set_error(err, errlen, "could not connect to PipeWire; is the daemon running?");
        pipewire_cleanup(st);
        return -1;
    }

    struct pw_properties *props = pw_properties_new(
        PW_KEY_MEDIA_TYPE, "Audio",
        PW_KEY_MEDIA_CATEGORY, "Capture",
        PW_KEY_MEDIA_ROLE, "Music",
        PW_KEY_STREAM_CAPTURE_SINK, "true",
        PW_KEY_NODE_NAME, "tricky-ssh-capture",
        PW_KEY_APP_NAME, "tricky-ssh",
        NULL);
    if (!props) {
        ts_set_error(err, errlen, "could not create PipeWire stream properties");
        pipewire_cleanup(st);
        return -1;
    }
    if (a->cfg.device && *a->cfg.device) {
        pw_properties_set(props, PW_KEY_TARGET_OBJECT, a->cfg.device);
    }
    st->stream = pw_stream_new(st->core, "tricky-ssh", props);
    if (!st->stream) {
        pw_properties_free(props);
        ts_set_error(err, errlen, "pw_stream_new failed");
        pipewire_cleanup(st);
        return -1;
    }
    pw_stream_add_listener(st->stream, &st->stream_listener, &stream_events, st);

    uint8_t pod_buffer[1024];
    struct spa_pod_builder builder = SPA_POD_BUILDER_INIT(pod_buffer, sizeof(pod_buffer));
    struct spa_pod *params[1];
    params[0] = spa_pod_builder_add_object(
        &builder,
        SPA_TYPE_OBJECT_Format, SPA_PARAM_EnumFormat,
        SPA_FORMAT_mediaType, SPA_POD_Id(SPA_MEDIA_TYPE_audio),
        SPA_FORMAT_mediaSubtype, SPA_POD_Id(SPA_MEDIA_SUBTYPE_raw),
        SPA_FORMAT_AUDIO_format, SPA_POD_Id(SPA_AUDIO_FORMAT_S16),
        SPA_FORMAT_AUDIO_rate, SPA_POD_Int(a->cfg.rate),
        SPA_FORMAT_AUDIO_channels, SPA_POD_Int(a->cfg.channels));

    /* RT_PROCESS is deliberately not set: the process callback takes the PCM
     * ring lock, which must not happen on a realtime thread. */
    int rc = pw_stream_connect(st->stream, PW_DIRECTION_INPUT, PW_ID_ANY,
                               PW_STREAM_FLAG_AUTOCONNECT | PW_STREAM_FLAG_MAP_BUFFERS,
                               (const struct spa_pod **)params, 1);
    if (rc < 0) {
        ts_set_error(err, errlen, "pw_stream_connect failed: %s", strerror(-rc));
        pipewire_cleanup(st);
        return -1;
    }

    if (pthread_create(&st->thread, NULL, pipewire_thread, st) != 0) {
        ts_set_error(err, errlen, "could not start the PipeWire thread");
        pipewire_cleanup(st);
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
            ts_set_error(err, errlen, "PipeWire capture timed out");
        } else {
            ts_set_error(err, errlen, "%s", message[0] ? message : "PipeWire capture failed");
        }
        pw_main_loop_quit(st->loop);
        pthread_join(st->thread, NULL);
        st->thread_started = 0;
        pipewire_cleanup(st);
        return -1;
    }

    a->backend_state = st;
    a->backend_close = ts_pipewire_close;
    snprintf(a->label, sizeof(a->label), "pipewire:%s",
             (a->cfg.device && *a->cfg.device) ? a->cfg.device : "default");
    return 0;
}

void ts_pipewire_close(ts_audio *a) {
    pipewire_state *st = a->backend_state;
    if (!st) {
        return;
    }
    if (st->loop) {
        pw_main_loop_quit(st->loop);
    }
    if (st->thread_started) {
        pthread_join(st->thread, NULL);
        st->thread_started = 0;
    }
    pipewire_cleanup(st);
    a->backend_state = NULL;
}

#else /* !TS_HAVE_PIPEWIRE */

int ts_pipewire_open(ts_audio *a, char *err, size_t errlen) {
    (void)a;
    ts_set_error(err, errlen,
                 "PipeWire support was not compiled in (install the PipeWire development headers and rebuild)");
    return -1;
}

void ts_pipewire_close(ts_audio *a) {
    (void)a;
}

#endif
