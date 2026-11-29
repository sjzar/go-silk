#ifndef __SKP_SILK_SDK_H
#define __SKP_SILK_SDK_H

struct silk_handle;

struct silk_handle *silk_decoder_init(void);
void silk_decoder_deinit(struct silk_handle *h);
int silk_decoder_process(struct silk_handle *h, unsigned char *frame, int frame_size, unsigned char *output_payload, int output_len);
int silk_decoder_process_ex(struct silk_handle *h, unsigned char *frame, int frame_size, int lost_flag, unsigned char *output_payload, int output_len, int *output_bytes);
int silk_decoder_set_sample_rate(struct silk_handle *h, int rate);

struct silk_encoder_handle;
struct silk_encoder_handle *silk_encoder_init(int sample_rate, int bit_rate, int complexity, int packet_ms);
void silk_encoder_deinit(struct silk_encoder_handle *h);
int silk_encoder_set_packet_duration(struct silk_encoder_handle *h, int packet_ms);
int silk_encoder_process(struct silk_encoder_handle *h, short *pcm, int samples, unsigned char *output, int output_capacity, int *output_bytes);

#endif /* __SKP_SILK_SDK_H */
