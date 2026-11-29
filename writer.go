package silk

import (
	"io"
)

type SilkWriter struct {
	output           io.Writer
	Decoder          *Decoder
	DecodedChunkSize int
}

func NewWriter(out io.Writer) *SilkWriter {
	writer := &SilkWriter{out, SilkInit(), 0}
	return writer
}

func (sw *SilkWriter) Write(p []byte) (int, error) {
	out, err := sw.Decoder.DecodeBytes(p)
	if err != nil {
		return 0, err
	}
	sw.DecodedChunkSize = len(out)

	if sw.DecodedChunkSize > 0 {
		_, err := sw.output.Write(out)
		if err != nil {
			return 0, err
		}
	}

	return len(p), nil
}

func (sw *SilkWriter) Close() error {
	out := sw.Decoder.Flush()
	err := sw.Decoder.Err()
	sw.Decoder.Close()
	if err != nil {
		return err
	}
	if len(out) == 0 {
		return nil
	}
	_, err = sw.output.Write(out)
	return err
}
