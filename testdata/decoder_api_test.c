#include <assert.h>
#include <stdlib.h>
#include <string.h>
#include "skp_silk_sdk.h"

enum {
    SAMPLES_PER_FRAME = 480,
    FRAME_BYTES = SAMPLES_PER_FRAME * 2,
    PACKET_BYTES = FRAME_BYTES * 5,
    CANARY = 0xa5
};

static void test_capacity(unsigned char *packet, int packet_size, int legacy) {
    unsigned char output[PACKET_BYTES + 2];
    unsigned char expected[PACKET_BYTES];
    int capacities[] = { 0, FRAME_BYTES - 1, PACKET_BYTES - 1, PACKET_BYTES };
    struct silk_handle *decoder = silk_decoder_init();
    assert(decoder != NULL);
    int output_bytes = 0;
    assert(silk_decoder_process_ex(decoder, packet, packet_size, 0,
                                  expected, sizeof(expected), &output_bytes) == 0);
    assert(output_bytes == sizeof(expected));
    silk_decoder_deinit(decoder);

    for (size_t index = 0; index < sizeof(capacities) / sizeof(*capacities); index++) {
        int capacity = capacities[index];
        decoder = silk_decoder_init();
        assert(decoder != NULL);
        memset(output, CANARY, sizeof(output));
        output_bytes = -1;
        if (legacy) {
            int result = silk_decoder_process(decoder, packet, packet_size, output + 1, capacity);
            assert(capacity == PACKET_BYTES ? result == PACKET_BYTES : result < 0);
        } else {
            int status = silk_decoder_process_ex(decoder, packet, packet_size, 0,
                                                 output + 1, capacity, &output_bytes);
            assert(status == (capacity == PACKET_BYTES ? 0 : -3));
            assert(output_bytes == (capacity == PACKET_BYTES ? PACKET_BYTES : 0));
        }
        size_t copied = capacity / FRAME_BYTES * FRAME_BYTES;
        assert(output[0] == CANARY);
        assert(memcmp(output + 1, expected, copied) == 0);
        for (size_t byte = copied + 1; byte < sizeof(output); byte++) {
            assert(output[byte] == CANARY);
        }
        silk_decoder_deinit(decoder);
    }
}

int main(void) {
    struct silk_encoder_handle *encoder = silk_encoder_init(24000, 40000, 2, 100);
    unsigned char packet[1024];
    short pcm[SAMPLES_PER_FRAME];
    int packet_size = 0;
    assert(encoder != NULL);
    for (int sample = 0; sample < SAMPLES_PER_FRAME; sample++) {
        pcm[sample] = (sample % 60 - 30) * 400;
    }
    for (int frame = 0; frame < 5; frame++) {
        assert(silk_encoder_process(encoder, pcm, SAMPLES_PER_FRAME,
                                    packet, sizeof(packet), &packet_size) == 0);
    }
    silk_encoder_deinit(encoder);
    assert(packet_size > 0 && packet_size <= sizeof(packet));
    test_capacity(packet, packet_size, 0);
    test_capacity(packet, packet_size, 1);
    return EXIT_SUCCESS;
}
