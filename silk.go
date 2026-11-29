package silk

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unsafe"
)

/*
#cgo CFLAGS: -I./csilk/ -w
#include <stdlib.h>
#include "skp_silk_sdk.h"
*/
import "C"

const (
	MAX_BYTES_PER_FRAME = 1024
	MAX_INPUT_FRAMES    = 5
	MAX_FRAME_LENGTH    = 480
	FRAME_LENGTH_MS     = 20
	MAX_API_FS_KHZ      = 48
)

var (
	errInvalidSampleRate = errors.New("silk: unsupported sample rate")
	errInvalidHeader     = errors.New("silk: invalid or truncated stream header")
	errTruncatedPacket   = errors.New("silk: truncated packet")
	errNoPackets         = errors.New("silk: stream contains no packets")
	errDecoderClosed     = errors.New("silk: decoder is closed")
)

type Handle *C.struct_silk_handle

type Decoder struct {
	handle    Handle
	remainder []byte
	closed    bool
	foundHead bool
	err       error
	rate      int
	packets   int
	ended     bool
}

func SilkInit() *Decoder {
	return &Decoder{handle: C.silk_decoder_init(), remainder: make([]byte, 0), rate: 24000}
}

func (d *Decoder) SetSampleRate(rate int) {
	if !validSampleRate(rate) {
		d.err = errInvalidSampleRate
		return
	}
	if d.closed || d.err != nil {
		return
	}
	if C.silk_decoder_set_sample_rate(d.handle, C.int(rate)) != 0 {
		d.err = errInvalidSampleRate
		return
	}
	d.rate = rate
}

func (d *Decoder) Err() error { return d.err }

func (d *Decoder) DecodeBytes(buf []byte) ([]byte, error) {
	if d.err != nil {
		return nil, d.err
	}
	if d.closed {
		d.err = errDecoderClosed
		return nil, d.err
	}
	if d.ended {
		return nil, nil
	}
	if len(buf) != 0 {
		d.remainder = append(d.remainder, buf...)
	}
	decoded, err := d.processAvailable(false)
	if err != nil {
		d.err = err
		return nil, err
	}
	return decoded, nil
}

func (d *Decoder) Decode(buf []byte) []byte {
	decoded, err := d.DecodeBytes(buf)
	if err != nil {
		return []byte{}
	}
	return decoded
}

func (d *Decoder) processAvailable(final bool) ([]byte, error) {
	var output []byte
	if d.handle == nil {
		return nil, errors.New("silk: decoder initialization failed")
	}
	if !d.foundHead {
		if len(d.remainder) >= 9 && string(d.remainder[:9]) == "#!SILK_V3" {
			d.remainder = d.remainder[9:]
			d.foundHead = true
		} else if len(d.remainder) >= 10 && string(d.remainder[1:10]) == "#!SILK_V3" {
			d.remainder = d.remainder[10:]
			d.foundHead = true
		} else if final {
			return nil, errInvalidHeader
		} else if len(d.remainder) > 10 {
			return nil, errInvalidHeader
		} else {
			return nil, nil
		}
	}
	for {
		if len(d.remainder) < 2 {
			if final && len(d.remainder) != 0 {
				return nil, errTruncatedPacket
			}
			break
		}
		length := int(int16(binary.LittleEndian.Uint16(d.remainder[:2])))
		if length < 0 {
			d.remainder = nil
			d.ended = true
			break
		}
		if length > MAX_BYTES_PER_FRAME {
			return nil, fmt.Errorf("silk: packet length %d exceeds %d", length, MAX_BYTES_PER_FRAME)
		}
		if len(d.remainder) < length+2 {
			if final {
				return nil, errTruncatedPacket
			}
			break
		}
		payload := d.remainder[2 : 2+length]
		outputBuffer := make([]byte, d.rate/50*2*MAX_INPUT_FRAMES)
		var framePointer *C.uchar
		lostFlag := 0
		if length == 0 {
			lostFlag = 1
		} else {
			framePointer = (*C.uchar)(unsafe.Pointer(&payload[0]))
		}
		var outputBytes C.int
		status := C.silk_decoder_process_ex(d.handle, framePointer, C.int(length), C.int(lostFlag),
			(*C.uchar)(unsafe.Pointer(&outputBuffer[0])), C.int(len(outputBuffer)), &outputBytes)
		if status != 0 {
			return nil, fmt.Errorf("silk: decoder returned status %d", int(status))
		}
		if outputBytes < 0 || int(outputBytes) > len(outputBuffer) {
			return nil, errors.New("silk: decoder returned invalid output length")
		}
		output = append(output, outputBuffer[:int(outputBytes)]...)
		d.packets++
		d.remainder = d.remainder[length+2:]
	}
	if final {
		if !d.foundHead {
			return nil, errInvalidHeader
		}
		if d.packets == 0 {
			return nil, errNoPackets
		}
	}
	return output, nil
}

func (d *Decoder) Close() {
	if d == nil || d.closed {
		return
	}
	d.closed = true
	if d.handle != nil {
		C.silk_decoder_deinit(d.handle)
		d.handle = nil
	}
}

func (d *Decoder) Flush() []byte {
	if d == nil || d.closed || d.err != nil {
		return []byte{}
	}
	decoded, err := d.processAvailable(true)
	if err != nil {
		d.err = err
		return []byte{}
	}
	return decoded
}

func validSampleRate(rate int) bool {
	return rate == 8000 || rate == 12000 || rate == 16000 || rate == 24000
}

func Decode(data []byte, sampleRate int) ([]byte, error) {
	if !validSampleRate(sampleRate) {
		return nil, errInvalidSampleRate
	}
	decoder := SilkInit()
	if decoder == nil || decoder.handle == nil {
		if decoder != nil {
			decoder.Close()
		}
		return nil, errors.New("silk: decoder initialization failed")
	}
	defer decoder.Close()
	decoder.SetSampleRate(sampleRate)
	decoded, err := decoder.DecodeBytes(data)
	if err != nil {
		return nil, err
	}
	final, err := decoder.processAvailable(true)
	if err != nil {
		return nil, err
	}
	decoded = append(decoded, final...)
	if decoder.packets == 0 {
		return nil, errNoPackets
	}
	return decoded, nil
}

type EncodeConfig struct {
	SampleRate       int
	BitRate          int
	Complexity       int
	PacketDurationMs int
	Tencent          bool
	DisableHeadroom  bool
}

func DefaultEncodeConfig() EncodeConfig {
	return EncodeConfig{SampleRate: 24000, BitRate: 40000, Complexity: 2, PacketDurationMs: 20, Tencent: true}
}

func Encode(pcmLE []byte, config EncodeConfig) ([]byte, error) {
	if len(pcmLE) == 0 || len(pcmLE)%2 != 0 {
		return nil, errors.New("silk: PCM must contain non-empty 16-bit samples")
	}
	if config.SampleRate == 0 {
		config.SampleRate = 24000
	}
	if config.BitRate == 0 {
		config.BitRate = 40000
	}
	if config.Complexity < 0 || config.Complexity > 2 {
		return nil, errors.New("silk: complexity must be between 0 and 2")
	}
	if config.PacketDurationMs == 0 {
		config.PacketDurationMs = 20
	}
	if !validSampleRate(config.SampleRate) || config.BitRate < 5000 || config.BitRate > 100000 {
		return nil, errors.New("silk: invalid sample rate or bitrate")
	}
	if config.PacketDurationMs != 20 && config.PacketDurationMs != 40 && config.PacketDurationMs != 60 && config.PacketDurationMs != 80 && config.PacketDurationMs != 100 {
		return nil, errors.New("silk: packet duration must be 20, 40, 60, 80, or 100 ms")
	}
	if len(pcmLE) > int(^uint32(0)>>1)-2 {
		return nil, errors.New("silk: PCM input is too large")
	}
	samples := make([]int16, (len(pcmLE)+1)/2)
	for i := range samples {
		samples[i] = int16(binary.LittleEndian.Uint16(pcmLE[i*2:]))
	}
	if !config.DisableHeadroom {
		var peak int64
		for _, sample := range samples {
			value := int64(sample)
			if value < 0 {
				value = -value
			}
			if value > peak {
				peak = value
			}
		}
		if peak > 28000 {
			gain := int64(28000) * 32768 / peak
			for i, sample := range samples {
				samples[i] = int16(int64(sample) * gain / 32768)
			}
		}
	}
	frameSamples := config.SampleRate / 50
	if len(samples)%frameSamples != 0 {
		samples = append(samples, make([]int16, frameSamples-len(samples)%frameSamples)...)
	}
	encoder := C.silk_encoder_init(C.int(config.SampleRate), C.int(config.BitRate), C.int(config.Complexity), C.int(config.PacketDurationMs))
	if encoder == nil {
		return nil, errors.New("silk: encoder initialization failed")
	}
	defer C.silk_encoder_deinit(encoder)
	output := make([]byte, 0, len(samples))
	if config.Tencent {
		output = append(output, 0x02)
	}
	output = append(output, []byte("#!SILK_V3")...)
	packetBuffer := make([]byte, MAX_BYTES_PER_FRAME)
	packetSamples := frameSamples * (config.PacketDurationMs / FRAME_LENGTH_MS)
	packetEnd := 0
	for offset := 0; offset < len(samples); offset += frameSamples {
		if offset == packetEnd {
			packetEnd = min(offset+packetSamples, len(samples))
			if packetEnd-offset < packetSamples {
				tailDurationMs := (packetEnd - offset) / frameSamples * FRAME_LENGTH_MS
				status := C.silk_encoder_set_packet_duration(encoder, C.int(tailDurationMs))
				if status != 0 {
					return nil, fmt.Errorf("silk: setting final packet duration returned status %d", int(status))
				}
			}
		}
		var packetBytes C.int
		pcmPointer := (*C.short)(unsafe.Pointer(&samples[offset]))
		status := C.silk_encoder_process(encoder, pcmPointer, C.int(frameSamples),
			(*C.uchar)(unsafe.Pointer(&packetBuffer[0])), C.int(len(packetBuffer)), &packetBytes)
		if status != 0 {
			return nil, fmt.Errorf("silk: encoder returned status %d", int(status))
		}
		if packetBytes == 0 && offset+frameSamples < packetEnd {
			continue
		}
		if packetBytes < 1 || packetBytes > MAX_BYTES_PER_FRAME {
			return nil, fmt.Errorf("silk: encoder returned invalid packet length %d", int(packetBytes))
		}
		var length [2]byte
		binary.LittleEndian.PutUint16(length[:], uint16(packetBytes))
		output = append(output, length[:]...)
		output = append(output, packetBuffer[:int(packetBytes)]...)
	}
	if !config.Tencent {
		output = append(output, 0xff, 0xff)
	}
	return output, nil
}
