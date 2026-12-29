#ifndef OVERDUB_AUDIO_H
#define OVERDUB_AUDIO_H

#include <stddef.h>

struct audio_backend {
	int (*load)(void);
	int (*open)(int rate, int channels);
	int (*write)(const unsigned char *pcm, size_t len);
	int (*start)(void);
	long long (*pending)(void);
	void (*close)(void);
};

extern const struct audio_backend audio_mixer;

int audio_open(int rate, int channels);
int audio_write(const unsigned char *pcm, size_t len);
int audio_start(void);
long long audio_pending(void);
void audio_close(void);

#endif
