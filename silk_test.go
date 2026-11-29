package silk

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func sinePCM(sampleRate int) []byte {
	pcm := make([]byte, sampleRate*2)
	for sample := 0; sample < sampleRate; sample++ {
		value := int16(math.Round(12000 * math.Sin(2*math.Pi*440*float64(sample)/float64(sampleRate))))
		binary.LittleEndian.PutUint16(pcm[sample*2:], uint16(value))
	}
	return pcm
}

func fullScalePCM(sampleRate int) []byte {
	pcm := make([]byte, sampleRate*2)
	for sample := 0; sample < sampleRate; sample++ {
		var value int16
		switch sample % 4 {
		case 0:
			value = -32768
		case 1:
			value = 32767
		case 2:
			value = 12000
		default:
			value = -12000
		}
		binary.LittleEndian.PutUint16(pcm[sample*2:], uint16(value))
	}
	return pcm
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	for _, config := range []EncodeConfig{
		DefaultEncodeConfig(),
		{SampleRate: 16000, Tencent: false},
	} {
		pcm := sinePCM(config.SampleRate)
		encoded, err := Encode(pcm, config)
		if err != nil {
			t.Fatal(err)
		}
		if config.Tencent && !bytes.HasPrefix(encoded, []byte("\x02#!SILK_V3")) {
			t.Fatalf("missing Tencent header: %x", encoded[:10])
		}
		if !config.Tencent && !bytes.HasPrefix(encoded, []byte("#!SILK_V3")) {
			t.Fatalf("missing standard header: %x", encoded[:9])
		}
		decoded, err := Decode(encoded, config.SampleRate)
		if err != nil {
			t.Fatal(err)
		}
		if len(decoded) != len(pcm) {
			t.Fatalf("decoded bytes = %d, want %d", len(decoded), len(pcm))
		}
		nonZero := false
		for index := 0; index < len(decoded); index += 2 {
			if binary.LittleEndian.Uint16(decoded[index:]) != 0 {
				nonZero = true
				break
			}
		}
		if !nonZero {
			t.Fatal("decoded output is empty")
		}
		if !config.Tencent && !bytes.HasSuffix(encoded, []byte{0xff, 0xff}) {
			t.Fatal("standard stream is missing end marker")
		}
		if config.Tencent && bytes.HasSuffix(encoded, []byte{0xff, 0xff}) {
			t.Fatal("Tencent stream has unexpected end marker")
		}

		fullScaleEncoded, err := Encode(fullScalePCM(config.SampleRate), config)
		if err != nil {
			t.Fatal(err)
		}
		fullScaleDecoded, err := Decode(fullScaleEncoded, config.SampleRate)
		if err != nil || len(fullScaleDecoded) != len(pcm) {
			t.Fatalf("full-scale round trip: bytes=%d err=%v", len(fullScaleDecoded), err)
		}
	}
}

func TestDecodeRejectsMalformedAndBuffersShortHeader(t *testing.T) {
	for _, stream := range [][]byte{
		[]byte("#!S"),
		append([]byte("#!SILK_V3"), 1),
		append(append([]byte("#!SILK_V3"), 1, 4), bytes.Repeat([]byte{0xff}, 1025)...),
		append(append([]byte("#!SILK_V3"), 0, 20), bytes.Repeat([]byte{0xff}, 5120)...),
		append(append([]byte("#!SILK_V3"), 1, 0), 0xff),
	} {
		if decoded, err := Decode(stream, 24000); err == nil || decoded != nil {
			t.Fatalf("Decode(%x) = %d bytes, %v; want nil and error", stream, len(decoded), err)
		}
	}

	decoder := SilkInit()
	defer decoder.Close()
	if decoded, err := decoder.DecodeBytes([]byte("#!S")); err != nil || len(decoded) != 0 {
		t.Fatalf("partial header = %x, %v", decoded, err)
	}
	if _, err := decoder.DecodeBytes([]byte("ILK_V3")); err != nil {
		t.Fatal(err)
	}
	if decoded := decoder.Flush(); len(decoded) != 0 || decoder.Err() == nil {
		t.Fatalf("empty stream flush = %x, %v", decoded, decoder.Err())
	}
}

func TestDecodeZeroLengthPacketProducesFrame(t *testing.T) {
	for _, rate := range []int{16000, 24000} {
		stream := append([]byte("#!SILK_V3"), 0, 0)
		decoded, err := Decode(stream, rate)
		if err != nil {
			t.Fatal(err)
		}
		if len(decoded) != rate/50*2 {
			t.Fatalf("rate %d: got %d bytes", rate, len(decoded))
		}
	}

	config := DefaultEncodeConfig()
	encoded, err := Encode(sinePCM(config.SampleRate), config)
	if err != nil {
		t.Fatal(err)
	}
	withComfortNoise := append([]byte("#!SILK_V3"), 0, 0)
	withComfortNoise = append(withComfortNoise, encoded[10:]...)
	decoded, err := Decode(withComfortNoise, config.SampleRate)
	if err != nil || len(decoded) != config.SampleRate/50*2+len(sinePCM(config.SampleRate)) {
		t.Fatalf("CNG followed by speech: got %d bytes, err=%v", len(decoded), err)
	}
}

func TestDecodeHeaderVariants(t *testing.T) {
	config := DefaultEncodeConfig()
	encoded, err := Encode(sinePCM(config.SampleRate), config)
	if err != nil {
		t.Fatal(err)
	}
	for _, stream := range [][]byte{encoded[1:], append([]byte{0x7f}, encoded[1:]...)} {
		decoded, err := Decode(stream, config.SampleRate)
		if err != nil || len(decoded) != len(sinePCM(config.SampleRate)) {
			t.Fatalf("header variant decoded %d bytes: %v", len(decoded), err)
		}
	}

	decoder := SilkInit()
	defer decoder.Close()
	var streamed []byte
	for offset := 0; offset < len(encoded); {
		end := offset + 3
		if end > len(encoded) {
			end = len(encoded)
		}
		chunk, err := decoder.DecodeBytes(encoded[offset:end])
		if err != nil {
			t.Fatal(err)
		}
		streamed = append(streamed, chunk...)
		offset = end
	}
	if len(streamed) != len(sinePCM(config.SampleRate)) {
		t.Fatalf("streamed decode returned %d bytes", len(streamed))
	}
}

func TestWriterCloseAlwaysClosesDecoder(t *testing.T) {
	config := DefaultEncodeConfig()
	encoded, err := Encode(sinePCM(config.SampleRate), config)
	if err != nil {
		t.Fatal(err)
	}
	writer := NewWriter(&bytes.Buffer{})
	if _, err := writer.Write(encoded); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if !writer.Decoder.closed {
		t.Fatal("writer close did not close decoder")
	}
}
