#include "audio.h"

static const struct audio_backend *backend;

int audio_open(int rate, int channels) {
	if (backend == NULL) {
		if (audio_mixer.load() != 0) return -1;
		backend = &audio_mixer;
	}
	return backend->open(rate, channels);
}

int audio_write(const unsigned char *pcm, size_t len) {
	return backend == NULL ? -1 : backend->write(pcm, len);
}

int audio_start(void) { return backend == NULL ? -1 : backend->start(); }

long long audio_pending(void) { return backend == NULL ? -1 : backend->pending(); }

void audio_close(void) {
	if (backend != NULL) backend->close();
}
