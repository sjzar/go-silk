package silk

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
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

func TestEncodeShortFinalPacket(t *testing.T) {
	config := DefaultEncodeConfig()
	config.PacketDurationMs = 40
	frameBytes := config.SampleRate / 50 * 2
	for _, frames := range []int{1, 3, 5} {
		t.Run(fmt.Sprintf("%dms", frames*20), func(t *testing.T) {
			encoded, err := Encode(sinePCM(config.SampleRate)[:frames*frameBytes], config)
			if err != nil {
				t.Fatal(err)
			}
			packets := 0
			for remaining := encoded[10:]; len(remaining) > 0; packets++ {
				if len(remaining) < 2 {
					t.Fatalf("short packet length field: %x", remaining)
				}
				size := int(binary.LittleEndian.Uint16(remaining))
				if size < 1 || size > MAX_BYTES_PER_FRAME || size > len(remaining)-2 {
					t.Fatalf("invalid packet size %d for %d remaining bytes", size, len(remaining))
				}
				remaining = remaining[2+size:]
			}
			if want := (frames + 1) / 2; packets != want {
				t.Errorf("encoded %d packets, want %d", packets, want)
			}
			decoded, err := Decode(encoded, config.SampleRate)
			if err != nil || len(decoded) != frames*frameBytes {
				t.Fatalf("decoded %d bytes, want %d: %v", len(decoded), frames*frameBytes, err)
			}
		})
	}
}

func TestEncodeHeadroom(t *testing.T) {
	for _, config := range []EncodeConfig{DefaultEncodeConfig(), {SampleRate: 16000}} {
		t.Run(fmt.Sprint(config.SampleRate), func(t *testing.T) {
			unprotected := config
			unprotected.DisableHeadroom = true
			loud := fullScalePCM(config.SampleRate)
			reference := make([]byte, len(loud))
			for index := 0; index < len(loud); index += 2 {
				sample := int16(binary.LittleEndian.Uint16(loud[index:]))
				limited := int16(int64(sample) * 28000 / 32768)
				binary.LittleEndian.PutUint16(reference[index:], uint16(limited))
			}
			withoutScaling, err := Encode(loud, unprotected)
			if err != nil {
				t.Fatal(err)
			}
			withScaling, err := Encode(reference, unprotected)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(withoutScaling, withScaling) {
				t.Fatal("full-scale PCM fixture must distinguish scaled and unscaled encoding")
			}
			quiet := sinePCM(config.SampleRate)
			for _, sample := range []struct {
				name      string
				input     []byte
				reference []byte
			}{
				{"full scale", loud, reference},
				{"below threshold", quiet, quiet},
			} {
				t.Run(sample.name, func(t *testing.T) {
					got, err := Encode(sample.input, config)
					if err != nil {
						t.Fatal(err)
					}
					want, err := Encode(sample.reference, unprotected)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got, want) {
						t.Fatal("protected encoding differs from independently scaled PCM")
					}
				})
			}
		})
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

func TestDecodeCorruptPacketAcrossOutputRates(t *testing.T) {
	for _, rate := range []int{8000, 12000, 16000, 24000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			for _, sample := range []struct {
				name   string
				stream []byte
				status string
			}{
				{"corrupt", append([]byte("#!SILK_V3"), 1, 0, 0xff), "decoder returned status"},
				{"1025 bytes", append([]byte("#!SILK_V3"), 1, 4), "packet length 1025 exceeds"},
				{"5120 bytes", append([]byte("#!SILK_V3"), 0, 20), "packet length 5120 exceeds"},
			} {
				t.Run(sample.name, func(t *testing.T) {
					checkError := func(t *testing.T, err error) {
						t.Helper()
						if err == nil || !strings.Contains(err.Error(), sample.status) {
							t.Errorf("error = %v, want %q", err, sample.status)
						}
					}
					if decoded, err := Decode(sample.stream, rate); decoded != nil {
						t.Errorf("Decode produced %d bytes, error = %v", len(decoded), err)
					} else {
						checkError(t, err)
					}

					decoder := SilkInit()
					defer decoder.Close()
					decoder.SetSampleRate(rate)
					if decoded, err := decoder.DecodeBytes(sample.stream); decoded != nil {
						t.Errorf("DecodeBytes produced %d bytes, error = %v", len(decoded), err)
					} else {
						checkError(t, err)
					}
					checkError(t, decoder.Err())

					legacy := SilkInit()
					defer legacy.Close()
					legacy.SetSampleRate(rate)
					if decoded := legacy.Decode(sample.stream); len(decoded) != 0 {
						t.Errorf("Decoder.Decode produced %d bytes", len(decoded))
					}
					checkError(t, legacy.Err())

					var output bytes.Buffer
					writer := NewWriter(&output)
					defer writer.Decoder.Close()
					writer.Decoder.SetSampleRate(rate)
					written, err := writer.Write(sample.stream)
					if written != 0 || output.Len() != 0 {
						t.Errorf("Writer.Write consumed %d bytes and produced %d bytes", written, output.Len())
					}
					checkError(t, err)
					checkError(t, writer.Close())
					if output.Len() != 0 {
						t.Errorf("Writer.Close produced %d bytes after a failed Write", output.Len())
					}
				})
			}
		})
	}
}

func TestDecodeTruncatedPacketAtEOF(t *testing.T) {
	config := DefaultEncodeConfig()
	encoded, err := Encode(sinePCM(config.SampleRate)[:config.SampleRate/50*2], config)
	if err != nil {
		t.Fatal(err)
	}
	truncated := encoded[:len(encoded)-1]
	if output, err := Decode(truncated, config.SampleRate); output != nil || !errors.Is(err, errTruncatedPacket) {
		t.Fatalf("Decode produced %d bytes, error = %v", len(output), err)
	}
	decoder := SilkInit()
	defer decoder.Close()
	if output, err := decoder.DecodeBytes(truncated); len(output) != 0 || err != nil {
		t.Fatalf("DecodeBytes before EOF produced %d bytes, error = %v", len(output), err)
	}
	if output := decoder.Flush(); len(output) != 0 || !errors.Is(decoder.Err(), errTruncatedPacket) {
		t.Fatalf("Decoder.Flush produced %d bytes, error = %v", len(output), decoder.Err())
	}

	var output bytes.Buffer
	writer := NewWriter(&output)
	defer writer.Decoder.Close()
	if written, err := writer.Write(truncated); written != len(truncated) || err != nil || output.Len() != 0 {
		t.Fatalf("Writer.Write consumed %d bytes, output = %d, error = %v", written, output.Len(), err)
	}
	if err := writer.Close(); !errors.Is(err, errTruncatedPacket) || output.Len() != 0 {
		t.Fatalf("Writer.Close produced %d bytes, error = %v", output.Len(), err)
	}
}

func TestDecodeClosedRecordsError(t *testing.T) {
	legacy := SilkInit()
	legacy.Close()
	if output := legacy.Decode([]byte("#!SILK_V3")); len(output) != 0 || legacy.Err() == nil || !strings.Contains(legacy.Err().Error(), "closed") {
		t.Fatalf("Decoder.Decode on closed decoder produced %d bytes, Err = %v", len(output), legacy.Err())
	}
	decoder := SilkInit()
	decoder.Close()
	output, err := decoder.DecodeBytes([]byte("#!SILK_V3"))
	if output != nil || err == nil || !errors.Is(decoder.Err(), err) || err.Error() != legacy.Err().Error() {
		t.Fatalf("Decoder.DecodeBytes on closed decoder produced %d bytes, error = %v, Err = %v", len(output), err, decoder.Err())
	}
}

func TestDecodeStopsAtEndMarker(t *testing.T) {
	config := DefaultEncodeConfig()
	config.Tencent = false
	encoded, err := Encode(sinePCM(config.SampleRate)[:config.SampleRate/50*2], config)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Decode(encoded, config.SampleRate)
	if err != nil {
		t.Fatal(err)
	}
	withTrailingData := append(bytes.Clone(encoded), encoded...)
	if got, err := Decode(withTrailingData, config.SampleRate); err != nil || !bytes.Equal(got, want) {
		t.Errorf("Decode with trailing data produced %d bytes, want %d: %v", len(got), len(want), err)
	}
	for _, boundary := range []int{len(encoded) - 2, len(encoded) - 1, len(encoded)} {
		t.Run(fmt.Sprint(boundary), func(t *testing.T) {
			decoder := SilkInit()
			defer decoder.Close()
			first, err := decoder.DecodeBytes(withTrailingData[:boundary])
			if err != nil || !bytes.Equal(first, want) {
				t.Fatalf("DecodeBytes before boundary produced %d bytes, want %d: %v", len(first), len(want), err)
			}
			if rest, err := decoder.DecodeBytes(withTrailingData[boundary:]); err != nil || len(rest) != 0 {
				t.Fatalf("DecodeBytes after boundary produced %d bytes, error = %v", len(rest), err)
			}
			if tail := decoder.Flush(); len(tail) != 0 || decoder.Err() != nil {
				t.Fatalf("Flush produced %d bytes, error = %v", len(tail), decoder.Err())
			}
		})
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

func TestDecodeComfortNoiseBetweenPackets(t *testing.T) {
	firstPacket := "c75fb1a3a6d0fdcfeeddb2171c668d9d48a5add4efb484810859a62947daacb734f115601d1e84ce91860e125331397e67"
	lastPacket := "bf7e4b068745c954f44b70855fcffde0e03a4cc86bf303e761dab42a5c943526445b79d4d4d69abc14abec4e74df0e6ac60f3fdc799cb7b1"
	stream := []byte("#!SILK_V3")
	for _, payloadHex := range []string{firstPacket, "", "", lastPacket} {
		payload, err := hex.DecodeString(payloadHex)
		if err != nil {
			t.Fatal(err)
		}
		stream = binary.LittleEndian.AppendUint16(stream, uint16(len(payload)))
		stream = append(stream, payload...)
	}
	for _, reference := range []struct {
		rate   int
		sha256 string
	}{
		{16000, "935053f6d19d0797a7fda3bad2206f7187982e849941556d548c23360982b5fa"},
		{24000, "35ea59c255bf5302cd37820ff99c2b95c7d2063aea0cfe67813896c7ce065d2e"},
	} {
		t.Run(fmt.Sprint(reference.rate), func(t *testing.T) {
			decoded, err := Decode(stream, reference.rate)
			frameBytes := reference.rate / 50 * 2
			if err != nil || len(decoded) != 4*frameBytes {
				t.Fatalf("Decode produced %d bytes, want %d: %v", len(decoded), 4*frameBytes, err)
			}
			if hash := fmt.Sprintf("%x", sha256.Sum256(decoded)); hash != reference.sha256 {
				t.Errorf("PCM hash = %s, want %s from direct SDK decode with two loss frames", hash, reference.sha256)
			}
			decoder := SilkInit()
			defer decoder.Close()
			decoder.SetSampleRate(reference.rate)
			var streamed []byte
			for offset := range stream {
				chunk, err := decoder.DecodeBytes(stream[offset : offset+1])
				if err != nil {
					t.Fatal(err)
				}
				streamed = append(streamed, chunk...)
			}
			if tail := decoder.Flush(); len(tail) != 0 || decoder.Err() != nil {
				t.Fatalf("Flush produced %d bytes, error = %v", len(tail), decoder.Err())
			}
			if !bytes.Equal(streamed, decoded) {
				t.Errorf("byte-by-byte DecodeBytes produced %d bytes differing from the SDK reference", len(streamed))
			}
		})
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
