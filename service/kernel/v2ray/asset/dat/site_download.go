package dat

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/v2fly/v2ray-core/v5/app/router/routercommon"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const maxSiteBytes = 64 << 20

func downloadSite(ctx context.Context, f *os.File, link, checksum string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil || req.URL.Host == "" || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return errors.New("invalid rules URL")
	}
	client := http.Client{Timeout: 90 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// url.Error can contain credentials or a private subscription token.
		return errors.New("rules download failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("rules server returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxSiteBytes {
		return errors.New("rules file exceeds 64 MiB")
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(resp.Body, maxSiteBytes+1))
	if err != nil {
		return fmt.Errorf("copying rules: %w", err)
	}
	if n == 0 || n > maxSiteBytes {
		return fmt.Errorf("%w: unexpected size %d", DamagedFile, n)
	}
	if checksum != "" && hex.EncodeToString(hash.Sum(nil)) != checksum {
		return fmt.Errorf("%w: SHA-256 mismatch", DamagedFile)
	}
	if err = f.Chmod(0644); err != nil {
		return err
	}
	return f.Sync()
}

// Decode the length-delimited GeoSiteList records separately. In particular,
// corrupt inputs must not turn a tiny wire field into millions of Go objects.
func validateSiteFile(ctx context.Context, path string) (map[string]bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() <= 0 || info.Size() > maxSiteBytes {
		return nil, DamagedFile
	}
	r := bufio.NewReader(f)
	codes := make(map[string]bool)
	var buf []byte
	for {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		tag, err := binary.ReadUvarint(r)
		if err == io.EOF {
			break
		}
		if err != nil || tag != uint64(protowire.EncodeTag(1, protowire.BytesType)) {
			return nil, DamagedFile
		}
		size, err := binary.ReadUvarint(r)
		if err != nil || size == 0 || size > uint64(info.Size()) {
			return nil, DamagedFile
		}
		if cap(buf) < int(size) {
			buf = make([]byte, size)
		}
		buf = buf[:size]
		if _, err = io.ReadFull(r, buf); err != nil {
			return nil, DamagedFile
		}
		code, entries, err := siteRecord(buf)
		if err != nil {
			return nil, err
		}
		if entries > 0 {
			codes[strings.ToLower(code)] = true
		}
	}
	if len(codes) == 0 {
		return nil, DamagedFile
	}
	return codes, nil
}

func siteRecord(b []byte) (string, int, error) {
	var name string
	count := 0
	var domain routercommon.Domain
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return "", 0, DamagedFile
		}
		b = b[n:]
		if num != 1 && num != 2 {
			n = protowire.ConsumeFieldValue(num, typ, b)
			if n < 0 {
				return "", 0, DamagedFile
			}
			b = b[n:]
			continue
		}
		if typ != protowire.BytesType {
			return "", 0, DamagedFile
		}
		value, n := protowire.ConsumeBytes(b)
		if n < 0 {
			return "", 0, DamagedFile
		}
		b = b[n:]
		if num == 1 {
			if len(value) == 0 || len(value) > 1024 || !utf8.Valid(value) || strings.TrimSpace(string(value)) == "" {
				return "", 0, DamagedFile
			}
			name = string(value)
			continue
		}
		if len(value) > 1<<20 || proto.Unmarshal(value, &domain) != nil || domain.Type < 0 || domain.Type > routercommon.Domain_Full || strings.TrimSpace(domain.Value) == "" {
			return "", 0, DamagedFile
		}
		count++
	}
	if name == "" {
		return "", 0, DamagedFile
	}
	return name, count, nil
}
