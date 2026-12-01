#include "internal.h"

#include <stdlib.h>
#include <string.h>

int ts_ring_init(ts_ring *r, size_t capacity) {
    if (!r || capacity == 0) {
        return -1;
    }
    memset(r, 0, sizeof(*r));
    r->data = calloc(capacity, sizeof(int16_t));
    if (!r->data) {
        return -1;
    }
    r->capacity = capacity;
    if (pthread_mutex_init(&r->lock, NULL) != 0) {
        free(r->data);
        r->data = NULL;
        return -1;
    }
    if (pthread_cond_init(&r->not_empty, NULL) != 0) {
        pthread_mutex_destroy(&r->lock);
        free(r->data);
        r->data = NULL;
        return -1;
    }
    if (pthread_cond_init(&r->not_full, NULL) != 0) {
        pthread_cond_destroy(&r->not_empty);
        pthread_mutex_destroy(&r->lock);
        free(r->data);
        r->data = NULL;
        return -1;
    }
    return 0;
}

void ts_ring_destroy(ts_ring *r) {
    if (!r) {
        return;
    }
    pthread_cond_destroy(&r->not_full);
    pthread_cond_destroy(&r->not_empty);
    pthread_mutex_destroy(&r->lock);
    free(r->data);
    r->data = NULL;
}

static void ring_copy_in(ts_ring *r, const int16_t *samples, size_t count) {
    size_t first = r->capacity - r->write;
    if (first > count) {
        first = count;
    }
    memcpy(r->data + r->write, samples, first * sizeof(int16_t));
    if (count > first) {
        memcpy(r->data, samples + first, (count - first) * sizeof(int16_t));
    }
    r->write = (r->write + count) % r->capacity;
}

static void ring_copy_out(ts_ring *r, int16_t *out, size_t count) {
    size_t first = r->capacity - r->read;
    if (first > count) {
        first = count;
    }
    memcpy(out, r->data + r->read, first * sizeof(int16_t));
    if (count > first) {
        memcpy(out + first, r->data, (count - first) * sizeof(int16_t));
    }
    r->read = (r->read + count) % r->capacity;
}

int ts_ring_push(ts_ring *r, const int16_t *samples, size_t count) {
    if (!r || !samples || count == 0) {
        return 0;
    }
    pthread_mutex_lock(&r->lock);
    while (count > 0) {
        if (r->stopped) {
            pthread_mutex_unlock(&r->lock);
            return -1;
        }
        size_t space = r->capacity - r->used;
        if (space == 0) {
            pthread_cond_wait(&r->not_full, &r->lock);
            continue;
        }
        size_t chunk = space < count ? space : count;
        ring_copy_in(r, samples, chunk);
        r->used += chunk;
        samples += chunk;
        count -= chunk;
        pthread_cond_signal(&r->not_empty);
    }
    pthread_mutex_unlock(&r->lock);
    return 0;
}

size_t ts_ring_push_nb(ts_ring *r, const int16_t *samples, size_t count) {
    if (!r || !samples || count == 0) {
        return 0;
    }
    pthread_mutex_lock(&r->lock);
    if (r->stopped) {
        pthread_mutex_unlock(&r->lock);
        return 0;
    }
    size_t space = r->capacity - r->used;
    size_t chunk = space < count ? space : count;
    if (chunk > 0) {
        ring_copy_in(r, samples, chunk);
        r->used += chunk;
        pthread_cond_signal(&r->not_empty);
    }
    pthread_mutex_unlock(&r->lock);
    return chunk;
}

size_t ts_ring_pop(ts_ring *r, int16_t *out, size_t max) {
    if (!r || !out || max == 0) {
        return 0;
    }
    pthread_mutex_lock(&r->lock);
    while (r->used == 0 && !r->stopped) {
        pthread_cond_wait(&r->not_empty, &r->lock);
    }
    if (r->used == 0) {
        pthread_mutex_unlock(&r->lock);
        return 0;
    }
    size_t chunk = r->used < max ? r->used : max;
    ring_copy_out(r, out, chunk);
    r->used -= chunk;
    pthread_cond_signal(&r->not_full);
    pthread_mutex_unlock(&r->lock);
    return chunk;
}

void ts_ring_stop(ts_ring *r) {
    if (!r) {
        return;
    }
    pthread_mutex_lock(&r->lock);
    r->stopped = 1;
    pthread_cond_broadcast(&r->not_empty);
    pthread_cond_broadcast(&r->not_full);
    pthread_mutex_unlock(&r->lock);
}
