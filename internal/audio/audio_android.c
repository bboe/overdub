#include "audio.h"

static const struct audio_backend *backend;

int audio_open(int rate, int channels) {
	if (backend == NULL) {
		if (audio_mixer.load() == 0) {
			backend = &audio_mixer;
		} else if (audio_sles.load() == 0) {
			backend = &audio_sles;
		} else {
			return -1;
		}
	}
	return backend->open(rate, channels);
}

int audio_write(const unsigned char *pcm, size_t len) {
	return backend == NULL ? -1 : backend->write(pcm, len);
}

int audio_start(void) { return backend == NULL ? -1 : backend->start(); }

long long audio_pending(void) { return backend == NULL ? -1 : backend->pending(); }

int audio_tail_ms(void) { return backend == NULL ? 0 : backend->tail_ms; }

int audio_proven_blocks(void) { return backend == NULL ? 0 : backend->proven_blocks; }

int audio_a2dp_ms(void) { return backend == NULL ? 0 : backend->a2dp_ms; }

int audio_pipe_ms(void) { return backend == NULL ? 0 : backend->pipe_ms; }

void audio_close(void) {
	if (backend != NULL) backend->close();
}
