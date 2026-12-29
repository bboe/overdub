#include "audio.h"

#include <SLES/OpenSLES.h>
#include <SLES/OpenSLES_Android.h>
#include <dlfcn.h>
#include <string.h>

#define CHUNK 1920
#define NUM_BUFFERS 16
#define TAIL_MS 400
#define PROVEN_BLOCKS 48
#define A2DP_MS 257
#define PIPE_MS 120
#define WRAP_MS(rate) ((1LL << 32) * 1000 / (rate))
#define WRAP_NEAR_MS 60000

static unsigned char pool[NUM_BUFFERS][CHUNK];
static int slot;
static int frame_bytes;
static int frame_rate;
static long long written;
static long long base;
static int restarted;
static int playing;
static SLmillisecond last_ms;

typedef SLresult (*create_engine_fn)(SLObjectItf *, SLuint32, const SLEngineOption *, SLuint32,
                                     const SLInterfaceID *, const SLboolean *);

static create_engine_fn create_engine;
static SLInterfaceID iid_engine, iid_play, iid_queue, iid_config;

static SLObjectItf engine_obj, mix_obj, player_obj;
static SLPlayItf player_play;
static SLAndroidSimpleBufferQueueItf player_queue;

#define TRY(expr)                                   \
	do {                                            \
		if ((expr) != SL_RESULT_SUCCESS) return -1; \
	} while (0)

#define TRY_INIT(expr)                   \
	do {                                 \
		if ((expr) != SL_RESULT_SUCCESS) { \
			sles_close();               \
			return -1;                   \
		}                                \
	} while (0)

static void sles_close(void);

static int iid(void *lib, const char *name, SLInterfaceID *out) {
	const SLInterfaceID *found = (const SLInterfaceID *)dlsym(lib, name);
	if (found == NULL) return -1;
	*out = *found;
	return 0;
}

static int sles_load(void) {
	if (create_engine != NULL) return 0;
	void *lib = dlopen("libOpenSLES.so", RTLD_NOW);
	if (lib == NULL) return -1;
	create_engine_fn create = (create_engine_fn)dlsym(lib, "slCreateEngine");
	if (create == NULL || iid(lib, "SL_IID_ENGINE", &iid_engine) != 0 ||
	    iid(lib, "SL_IID_PLAY", &iid_play) != 0 ||
	    iid(lib, "SL_IID_BUFFERQUEUE", &iid_queue) != 0 ||
	    iid(lib, "SL_IID_ANDROIDCONFIGURATION", &iid_config) != 0) {
		return -1;
	}
	create_engine = create;
	return 0;
}

static SLuint32 milli_hz(int rate) {
	switch (rate) {
	case 8000: return SL_SAMPLINGRATE_8;
	case 16000: return SL_SAMPLINGRATE_16;
	case 22050: return SL_SAMPLINGRATE_22_05;
	case 24000: return SL_SAMPLINGRATE_24;
	case 32000: return SL_SAMPLINGRATE_32;
	case 44100: return SL_SAMPLINGRATE_44_1;
	case 48000: return SL_SAMPLINGRATE_48;
	default: return 0;
	}
}

static int sles_open(int rate, int channels) {
	SLuint32 sl_rate = milli_hz(rate);
	if (sl_rate == 0 || channels < 1 || channels > 2) return -1;

	frame_bytes = channels * 2;
	frame_rate = rate;
	slot = 0;
	written = 0;
	base = 0;
	restarted = 0;
	playing = 0;
	last_ms = 0;

	TRY_INIT(create_engine(&engine_obj, 0, NULL, 0, NULL, NULL));
	TRY_INIT((*engine_obj)->Realize(engine_obj, SL_BOOLEAN_FALSE));
	SLEngineItf engine;
	TRY_INIT((*engine_obj)->GetInterface(engine_obj, iid_engine, &engine));
	TRY_INIT((*engine)->CreateOutputMix(engine, &mix_obj, 0, NULL, NULL));
	TRY_INIT((*mix_obj)->Realize(mix_obj, SL_BOOLEAN_FALSE));

	SLDataLocator_AndroidSimpleBufferQueue loc = {
	    SL_DATALOCATOR_ANDROIDSIMPLEBUFFERQUEUE, NUM_BUFFERS};
	SLDataFormat_PCM fmt = {
	    SL_DATAFORMAT_PCM, (SLuint32)channels, sl_rate,
	    SL_PCMSAMPLEFORMAT_FIXED_16, SL_PCMSAMPLEFORMAT_FIXED_16,
	    channels == 1 ? SL_SPEAKER_FRONT_CENTER
	                  : (SL_SPEAKER_FRONT_LEFT | SL_SPEAKER_FRONT_RIGHT),
	    SL_BYTEORDER_LITTLEENDIAN};
	SLDataSource src = {&loc, &fmt};
	SLDataLocator_OutputMix omix = {SL_DATALOCATOR_OUTPUTMIX, mix_obj};
	SLDataSink sink = {&omix, NULL};

	const SLInterfaceID ids[] = {iid_queue, iid_config};
	const SLboolean req[] = {SL_BOOLEAN_TRUE, SL_BOOLEAN_FALSE};
	TRY_INIT((*engine)->CreateAudioPlayer(engine, &player_obj, &src, &sink, 2, ids, req));

	SLAndroidConfigurationItf config;
	if ((*player_obj)->GetInterface(player_obj, iid_config, &config)
	    == SL_RESULT_SUCCESS) {
		SLint32 stream = SL_ANDROID_STREAM_MEDIA;
		(*config)->SetConfiguration(config, SL_ANDROID_KEY_STREAM_TYPE, &stream,
		                            sizeof(stream));
	}

	TRY_INIT((*player_obj)->Realize(player_obj, SL_BOOLEAN_FALSE));
	TRY_INIT((*player_obj)->GetInterface(player_obj, iid_play, &player_play));
	TRY_INIT((*player_obj)->GetInterface(player_obj, iid_queue, &player_queue));
	return 0;
}

static long long sles_pending(void) {
	if (player_play == NULL || restarted) return -1;

	SLmillisecond ms;
	TRY((*player_play)->GetPosition(player_play, &ms));
	if (ms < last_ms) {
		if (last_ms < WRAP_MS(frame_rate) - WRAP_NEAR_MS) {
			restarted = 1;
			return -1;
		}
		base += 1LL << 32;
	}
	last_ms = ms;
	long long frames = written - base - (long long)ms * frame_rate / 1000;
	return frames <= frame_rate / 1000 ? 0 : frames;
}

static int sles_start(void) {
	if (player_play == NULL) return -1;
	if (playing) return 0;
	TRY((*player_play)->SetPlayState(player_play, SL_PLAYSTATE_PLAYING));
	playing = 1;
	return 0;
}

static int sles_write(const unsigned char *pcm, size_t len) {
	if (player_queue == NULL) return -1;
	if (sles_pending() < 0) {
		int rate = frame_rate, channels = frame_bytes / 2;
		sles_close();
		if (sles_open(rate, channels) != 0) return -1;
	}

	SLAndroidSimpleBufferQueueState state;
	if ((*player_queue)->GetState(player_queue, &state) != SL_RESULT_SUCCESS) return -1;
	if (state.count >= NUM_BUFFERS) return sles_start() == 0 ? 0 : -1;

	size_t n = len > CHUNK ? CHUNK : len;
	n -= n % (size_t)frame_bytes;
	if (n == 0) return -1;

	memcpy(pool[slot], pcm, n);
	if ((*player_queue)->Enqueue(player_queue, pool[slot], n) != SL_RESULT_SUCCESS) {
		return -1;
	}
	written += (long long)(n / (size_t)frame_bytes);
	slot = (slot + 1) % NUM_BUFFERS;
	return (int)n;
}

static void sles_close(void) {
	if (player_play != NULL) {
		(*player_play)->SetPlayState(player_play, SL_PLAYSTATE_STOPPED);
		player_play = NULL;
	}
	player_queue = NULL;
	if (player_obj != NULL) {
		(*player_obj)->Destroy(player_obj);
		player_obj = NULL;
	}
	if (mix_obj != NULL) {
		(*mix_obj)->Destroy(mix_obj);
		mix_obj = NULL;
	}
	if (engine_obj != NULL) {
		(*engine_obj)->Destroy(engine_obj);
		engine_obj = NULL;
	}
}

const struct audio_backend audio_sles = {
    sles_load, sles_open, sles_write, sles_start, sles_pending, sles_close, TAIL_MS,
    PROVEN_BLOCKS, A2DP_MS, PIPE_MS};
