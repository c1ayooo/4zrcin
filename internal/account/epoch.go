package account

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// Console session revocation is an epoch, not a key file. The console signing
// key is derived from the instance secret and a persisted integer, so a
// password change invalidates every outstanding console token by bumping the
// epoch — while the instance secret (which also seeds the Hub credential)
// stays byte-identical. Epoch 0 is the pre-epoch format: the signing key is the
// instance secret itself, so sessions issued by an older build keep verifying
// after the upgrade.
const (
	consoleEpochName = "console.epoch"
	consoleKeyDomain = "4zrcin/console-session/v1\x00"
)

// ConsoleEpochPath is the instance-level epoch file inside the data directory.
func ConsoleEpochPath(dataDir string) string {
	return filepath.Join(dataDir, consoleEpochName)
}

// ConsoleSigningKey derives the console session signing key. Epoch 0 returns
// the instance secret unchanged (the upgrade path); every later epoch is the
// raw HMAC-SHA256 digest of the domain-separated decimal epoch — 32 bytes,
// which satisfies NewSigner's minimum. The Hub credential derives from the
// instance secret in its own domain (hubAccessToken) and is not affected.
func ConsoleSigningKey(instanceSecret []byte, epoch uint64) []byte {
	if epoch == 0 {
		return instanceSecret
	}
	mac := hmac.New(sha256.New, instanceSecret)
	_, _ = mac.Write([]byte(consoleKeyDomain))
	_, _ = mac.Write([]byte(strconv.FormatUint(epoch, 10)))
	return mac.Sum(nil)
}

// ConsoleEpoch is the persisted console signing epoch. The file holds one
// decimal integer; a missing file is epoch 0, which is what an instance that
// predates the epoch reads as. A file that exists but does not parse is an
// error: reading it as 0 would resurrect every session the operator thought
// was revoked, and inventing a new value would log everyone out without
// saying why.
type ConsoleEpoch struct {
	path  string
	mu    sync.Mutex
	value uint64
}

// OpenConsoleEpoch reads path. A missing file is epoch 0.
func OpenConsoleEpoch(path string) (*ConsoleEpoch, error) {
	e := &ConsoleEpoch{path: path}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return e, nil
	case err != nil:
		return nil, fmt.Errorf("读取会话签名纪元 %s：%w", path, err)
	}
	text := strings.TrimSpace(string(raw))
	value, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("会话签名纪元 %s 不是合法的十进制整数：%q", path, text)
	}
	e.value = value
	return e, nil
}

// Value reports the epoch currently held in memory.
func (e *ConsoleEpoch) Value() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.value
}

// Bump advances the epoch by one and persists it atomically (temp file in the
// same directory, fsync, rename, directory fsync) before updating memory. A
// failed write leaves both the file and the in-memory value untouched, so the
// caller reports the error instead of installing a key a restart would not
// reproduce.
func (e *ConsoleEpoch) Bump() (uint64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.value == math.MaxUint64 {
		return 0, fmt.Errorf("会话签名纪元 %s 已达上限 %d", e.path, e.value)
	}
	next := e.value + 1
	if err := writeFileAtomic(e.path, []byte(strconv.FormatUint(next, 10)+"\n"), 0o600); err != nil {
		return 0, fmt.Errorf("写入会话签名纪元 %s：%w", e.path, err)
	}
	e.value = next
	return next, nil
}

// writeFileAtomic replaces path with data: write a temp file beside it, sync
// it, rename, then sync the directory so the rename survives a crash. A crash
// leaves either the old file or the new one, never a truncated integer that
// the next start would refuse — and a returned success means a restart reads
// the same epoch.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".console.epoch-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		_ = f.Close()
		_ = os.Remove(tmp) // no-op once renamed
	}()
	if err := f.Chmod(perm); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	// Windows cannot open a directory for fsync; the rename is still atomic
	// there, only the power-loss durability window is wider. The data
	// directory is required to be a local disk, where this succeeds.
	if runtime.GOOS != "windows" {
		d, err := os.Open(dir)
		if err != nil {
			return err
		}
		syncErr := d.Sync()
		closeErr := d.Close()
		if syncErr != nil {
			return syncErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
