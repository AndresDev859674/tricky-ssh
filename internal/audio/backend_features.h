#ifndef TRICKY_SSH_AUDIO_BACKEND_FEATURES_H
#define TRICKY_SSH_AUDIO_BACKEND_FEATURES_H

/*
 * The native backends are optional. A backend is compiled only when its
 * development headers are visible to the compiler; the shared libraries
 * themselves are opened with dlopen at runtime. This keeps `go build`
 * working on systems that have some, none, or only the runtime copies of
 * the audio stacks installed.
 *
 * PipeWire's headers normally live under /usr/include/pipewire-0.3 and
 * /usr/include/spa-0.2, which capture_cgo.go adds to the include path.
 * PulseAudio and ALSA headers normally live directly under /usr/include.
 *
 * Defining TS_DISABLE_NATIVE_AUDIO forces every backend off. It is useful
 * for verifying the stub build (for example on a CI image without any
 * audio development packages).
 */
#if defined(TS_DISABLE_NATIVE_AUDIO)
#  define TS_HAVE_PIPEWIRE 0
#  define TS_HAVE_PULSE 0
#  define TS_HAVE_ALSA 0
#elif defined(__has_include)
#  if __has_include(<pipewire/pipewire.h>) && __has_include(<spa/param/audio/raw.h>)
#    define TS_HAVE_PIPEWIRE 1
#  else
#    define TS_HAVE_PIPEWIRE 0
#  endif
#  if __has_include(<pulse/pulseaudio.h>)
#    define TS_HAVE_PULSE 1
#  else
#    define TS_HAVE_PULSE 0
#  endif
#  if __has_include(<alsa/asoundlib.h>)
#    define TS_HAVE_ALSA 1
#  else
#    define TS_HAVE_ALSA 0
#  endif
#else
#  define TS_HAVE_PIPEWIRE 0
#  define TS_HAVE_PULSE 0
#  define TS_HAVE_ALSA 0
#endif

#endif
