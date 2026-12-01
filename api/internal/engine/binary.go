package engine

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
)

// MaxBinaryChunk is the most of the engine's binary one Binary call reads:
// rak_engine_binary hands it on as base64, in an answer the agent gateway
// cuts at 16 MiB.
const MaxBinaryChunk = 4 << 20

// BinaryChunk is a range of the engine's binary, gzipped, as the tools
// serve it (GET /v1/binary): Data from Offset, of Total bytes in all, whose
// SHA-256 is SHA256.
type BinaryChunk struct {
	Data   []byte
	Offset int64
	Total  int64
	SHA256 string
}

var contentRangeRe = regexp.MustCompile(`^bytes (\d+)-(\d+)/(\d+)$`)

// Binary reads length bytes (MaxBinaryChunk at most) of the engine's binary
// from offset: what a run's .rak/engine.sh fetches the engine with, a
// chunk at a time, through RAK's MCP server.
func (t *Tools) Binary(ctx context.Context, offset, length int64) (BinaryChunk, error) {
	const route = "/v1/binary"
	if offset < 0 || length <= 0 {
		return BinaryChunk{}, fmt.Errorf("engine: a range of the binary is from 0, of 1 byte or more")
	}
	length = min(length, MaxBinaryChunk)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.at(route), nil)
	if err != nil {
		return BinaryChunk{}, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
	resp, err := t.hc.Do(req)
	if err != nil {
		return BinaryChunk{}, fmt.Errorf("engine: the tools could not be asked %s: %w", route, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBinaryChunk+1))
	if err != nil {
		return BinaryChunk{}, fmt.Errorf("engine: the tools' answer to %s could not be read: %w", route, err)
	}
	out := BinaryChunk{Offset: offset, SHA256: resp.Header.Get("X-Engine-Sha256")}
	switch resp.StatusCode {
	case http.StatusPartialContent:
		m := contentRangeRe.FindStringSubmatch(resp.Header.Get("Content-Range"))
		if m == nil {
			return BinaryChunk{}, &StatusError{Route: route, Status: resp.StatusCode, Body: "no Content-Range"}
		}
		first, _ := strconv.ParseInt(m[1], 10, 64)
		total, _ := strconv.ParseInt(m[3], 10, 64)
		if first != offset || int64(len(data)) > length {
			return BinaryChunk{}, &StatusError{Route: route, Status: resp.StatusCode, Body: "another range than asked"}
		}
		out.Data, out.Total = data, total
	case http.StatusRequestedRangeNotSatisfiable:
		// Past the end: nothing more to read.
		var total int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes */%d", &total); err != nil {
			return BinaryChunk{}, &StatusError{Route: route, Status: resp.StatusCode, Body: string(data)}
		}
		out.Total = total
	case http.StatusOK:
		// A whole too small to be asked a range of.
		if int64(len(data)) > MaxBinaryChunk {
			return BinaryChunk{}, &StatusError{Route: route, Status: resp.StatusCode, Body: "a whole over the chunk"}
		}
		out.Total = int64(len(data))
		if offset < out.Total {
			out.Data = data[offset:min(out.Total, offset+length)]
		}
	default:
		return BinaryChunk{}, &StatusError{Route: route, Status: resp.StatusCode, Body: string(data)}
	}
	if out.SHA256 == "" {
		return BinaryChunk{}, &StatusError{Route: route, Status: resp.StatusCode, Body: "no X-Engine-Sha256"}
	}
	return out, nil
}
