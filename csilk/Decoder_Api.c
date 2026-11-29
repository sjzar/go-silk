#include <stdlib.h>
#include <string.h>
#include "SKP_Silk_SDK_API.h"
#include "SKP_Silk_define.h"
#include "skp_silk_sdk.h"

#define MAX_INPUT_FRAMES 5

typedef struct silk_handle {
    SKP_SILK_SDK_DecControlStruct dec_ctrl;
    SKP_uint8 *dec_state;
} silk_handle_t;

struct silk_handle *silk_decoder_init(void) {
    silk_handle_t *handle = calloc(1, sizeof(*handle));
    SKP_int32 dec_size = 0;
    if (handle == NULL) return NULL;
    if (SKP_Silk_SDK_Get_Decoder_Size(&dec_size) != 0 || dec_size <= 0) {
        free(handle);
        return NULL;
    }
    handle->dec_state = calloc(1, (size_t)dec_size);
    if (handle->dec_state == NULL) {
        free(handle);
        return NULL;
    }
    if (SKP_Silk_SDK_InitDecoder(handle->dec_state) != 0) {
        free(handle->dec_state);
        free(handle);
        return NULL;
    }
    handle->dec_ctrl.API_sampleRate = 24000;
    handle->dec_ctrl.framesPerPacket = 1;
    return (struct silk_handle *)handle;
}

void silk_decoder_deinit(struct silk_handle *opaque) {
    silk_handle_t *handle = (silk_handle_t *)opaque;
    if (handle == NULL) return;
    free(handle->dec_state);
    free(handle);
}

int silk_decoder_process_ex(struct silk_handle *opaque, unsigned char *frame, int frame_size,
                            int lost_flag, unsigned char *output_payload, int output_len,
                            int *output_bytes) {
    silk_handle_t *handle = (silk_handle_t *)opaque;
    SKP_int16 decoded_frame[MAX_API_FS_KHZ * FRAME_LENGTH_MS];
    int total_samples = 0;
    int frame_count = 0;
    if (output_bytes != NULL) *output_bytes = 0;
    if (handle == NULL || output_payload == NULL || output_bytes == NULL || frame_size < 0 ||
        (!lost_flag && frame_size > 0 && frame == NULL) || output_len < 0) return -1;
    do {
        SKP_int16 samples = 0;
        SKP_int status;
        if (++frame_count > MAX_INPUT_FRAMES) return -2;
        status = SKP_Silk_SDK_Decode(handle->dec_state, &handle->dec_ctrl, lost_flag,
                                     lost_flag ? NULL : frame, frame_size,
                                     decoded_frame, &samples);
        if (status != 0) return status;
        if (samples < 0 || samples > MAX_API_FS_KHZ * FRAME_LENGTH_MS ||
            samples > output_len / 2 - total_samples) return -3;
        memcpy(output_payload + total_samples * 2, decoded_frame, samples * sizeof(*decoded_frame));
        total_samples += samples;
        lost_flag = 0;
    } while (handle->dec_ctrl.moreInternalDecoderFrames);
    *output_bytes = total_samples * 2;
    return 0;
}

int silk_decoder_process(struct silk_handle *h, unsigned char *frame, int frame_size,
                         unsigned char *output_payload, int output_len) {
    int output_bytes = 0;
    int status = silk_decoder_process_ex(h, frame, frame_size, 0, output_payload,
                                         output_len, &output_bytes);
    return status == 0 ? output_bytes : -1;
}

int silk_decoder_set_sample_rate(struct silk_handle *opaque, int rate) {
    silk_handle_t *handle = (silk_handle_t *)opaque;
    if (handle == NULL || (rate != 8000 && rate != 12000 && rate != 16000 && rate != 24000)) return -1;
    handle->dec_ctrl.API_sampleRate = rate;
    return 0;
}

typedef struct silk_encoder_handle {
    SKP_SILK_SDK_EncControlStruct enc_ctrl;
    SKP_uint8 *enc_state;
} silk_encoder_handle_t;

int silk_encoder_set_packet_duration(struct silk_encoder_handle *opaque, int packet_ms) {
    silk_encoder_handle_t *handle = (silk_encoder_handle_t *)opaque;
    if (handle == NULL || packet_ms < 20 || packet_ms > 100 || packet_ms % 20 != 0) return -1;
    handle->enc_ctrl.packetSize = handle->enc_ctrl.API_sampleRate * packet_ms / 1000;
    return 0;
}

struct silk_encoder_handle *silk_encoder_init(int sample_rate, int bit_rate, int complexity, int packet_ms) {
    silk_encoder_handle_t *handle;
    SKP_int32 enc_size = 0;
    if ((sample_rate != 8000 && sample_rate != 12000 && sample_rate != 16000 && sample_rate != 24000) ||
        bit_rate <= 0 || complexity < 0 || complexity > 2) return NULL;
    handle = calloc(1, sizeof(*handle));
    if (handle == NULL) return NULL;
    if (SKP_Silk_SDK_Get_Encoder_Size(&enc_size) != 0 || enc_size <= 0) {
        free(handle);
        return NULL;
    }
    handle->enc_state = calloc(1, (size_t)enc_size);
    if (handle->enc_state == NULL) {
        free(handle);
        return NULL;
    }
    if (SKP_Silk_SDK_InitEncoder(handle->enc_state, &handle->enc_ctrl) != 0) {
        free(handle->enc_state);
        free(handle);
        return NULL;
    }
    handle->enc_ctrl.API_sampleRate = sample_rate;
    handle->enc_ctrl.maxInternalSampleRate = sample_rate;
    if (silk_encoder_set_packet_duration(handle, packet_ms) != 0) {
        silk_encoder_deinit(handle);
        return NULL;
    }
    handle->enc_ctrl.bitRate = bit_rate;
    handle->enc_ctrl.packetLossPercentage = 0;
    handle->enc_ctrl.complexity = complexity;
    handle->enc_ctrl.useInBandFEC = 0;
    handle->enc_ctrl.useDTX = 0;
    return (struct silk_encoder_handle *)handle;
}

void silk_encoder_deinit(struct silk_encoder_handle *opaque) {
    silk_encoder_handle_t *handle = (silk_encoder_handle_t *)opaque;
    if (handle == NULL) return;
    free(handle->enc_state);
    free(handle);
}

int silk_encoder_process(struct silk_encoder_handle *opaque, short *pcm, int samples,
                         unsigned char *output, int output_capacity, int *output_bytes) {
    silk_encoder_handle_t *handle = (silk_encoder_handle_t *)opaque;
    SKP_int16 bytes;
    int status;
    if (output_bytes != NULL) *output_bytes = 0;
    if (handle == NULL || pcm == NULL || output == NULL || output_bytes == NULL || samples <= 0 || output_capacity <= 0) return -1;
    bytes = (SKP_int16)output_capacity;
    status = SKP_Silk_SDK_Encode(handle->enc_state, &handle->enc_ctrl, pcm, samples, output, &bytes);
    if (status != 0) return status;
    *output_bytes = bytes;
    return 0;
}
