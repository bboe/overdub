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
	int tail_ms;
	int proven_blocks;
	int a2dp_ms;
	int pipe_ms;
};

extern const struct audio_backend audio_mixer;
extern const struct audio_backend audio_sles;

int audio_open(int rate, int channels);
int audio_write(const unsigned char *pcm, size_t len);
int audio_start(void);
long long audio_pending(void);
int audio_tail_ms(void);
int audio_proven_blocks(void);
int audio_a2dp_ms(void);
int audio_pipe_ms(void);
void audio_close(void);

#endif
