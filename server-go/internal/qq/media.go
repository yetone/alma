package qq

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	md5TenMSize              = 10_002_432
	uploadPrepareQuotaCode   = 40034101
	maxChunkedConcurrency    = 10
	partPutTimeout           = 5 * time.Minute
	smallUploadRetryAttempts = 3
)

// MemoryUploadCache is a bounded TTL cache implementing UploadCache.
type MemoryUploadCache struct {
	cap   int
	mu    sync.Mutex
	items map[string]cachedUpload
	order []string
}

type cachedUpload struct {
	fileInfo string
	expires  time.Time
}

// NewMemoryUploadCache creates an upload cache with at most cap entries.
func NewMemoryUploadCache(cap int) *MemoryUploadCache {
	if cap <= 0 {
		cap = 256
	}
	return &MemoryUploadCache{
		cap:   cap,
		items: make(map[string]cachedUpload, cap),
	}
}

func (c *MemoryUploadCache) Get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	it, ok := c.items[key]
	if !ok || time.Now().After(it.expires) {
		delete(c.items, key)
		return "", false
	}
	return it.fileInfo, true
}

func (c *MemoryUploadCache) Set(key, fileInfo string, ttl time.Duration) {
	if key == "" || fileInfo == "" || ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.items[key]; !exists {
		c.order = append(c.order, key)
		if len(c.order) > c.cap {
			oldest := c.order[0]
			c.order = c.order[1:]
			delete(c.items, oldest)
		}
	}
	c.items[key] = cachedUpload{
		fileInfo: fileInfo,
		expires:  time.Now().Add(ttl),
	}
}

func uploadCacheKey(target ReplyTarget, fileType MediaFileType, md5Hex string) string {
	return fmt.Sprintf("%s:%s:%d:%s", target.Scope, target.TargetID, fileType, md5Hex)
}

// uploadSmall uploads a file < LargeFileThreshold via base64 POST /files.
func (c *Client) uploadSmall(ctx context.Context, target ReplyTarget, fileType MediaFileType, localPath string) (*UploadResult, error) {
	raw, err := os.ReadFile(localPath)
	if err != nil {
		return nil, err
	}
	sum := md5.Sum(raw)
	md5Hex := hex.EncodeToString(sum[:])
	cacheKey := uploadCacheKey(target, fileType, md5Hex)
	if c.Cache != nil {
		if fi, ok := c.Cache.Get(cacheKey); ok {
			return &UploadResult{FileInfo: fi}, nil
		}
	}

	payload := map[string]any{
		"file_type":    int(fileType),
		"file_data":    base64.StdEncoding.EncodeToString(raw),
		"srv_send_msg": false,
	}
	if fileType == MediaFile {
		payload["file_name"] = sanitizeFileName(filepath.Base(localPath))
	}

	var res UploadResult
	var lastErr error
	for attempt := 0; attempt < smallUploadRetryAttempts; attempt++ {
		err = c.doJSON(ctx, http.MethodPost, mediaUploadPath(target.Scope, target.TargetID), payload, &res)
		if err == nil {
			if c.Cache != nil && res.FileInfo != "" {
				ttl := time.Duration(res.TTL) * time.Second
				if ttl <= 0 {
					ttl = 24 * time.Hour
				}
				c.Cache.Set(cacheKey, res.FileInfo, ttl)
			}
			return &res, nil
		}
		lastErr = err
		if attempt+1 < smallUploadRetryAttempts {
			t := time.NewTimer(time.Second << attempt)
			select {
			case <-ctx.Done():
				t.Stop()
				return nil, ctx.Err()
			case <-t.C:
			}
		}
	}
	return nil, lastErr
}

type fileHashes struct {
	md5Hex    string
	sha1Hex   string
	md510MHex string
}

func computeFileHashes(path string) (fileHashes, error) {
	f, err := os.Open(path)
	if err != nil {
		return fileHashes{}, err
	}
	defer f.Close()

	hMD5 := md5.New()
	hSHA1 := sha1.New()
	h10M := md5.New()
	buf := make([]byte, 256*1024)
	var readTotal int64

	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			_, _ = hMD5.Write(chunk)
			_, _ = hSHA1.Write(chunk)
			if readTotal < md5TenMSize {
				rem := md5TenMSize - readTotal
				if int64(n) <= rem {
					_, _ = h10M.Write(chunk)
				} else {
					_, _ = h10M.Write(chunk[:rem])
				}
			}
			readTotal += int64(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fileHashes{}, rerr
		}
	}
	return fileHashes{
		md5Hex:    hex.EncodeToString(hMD5.Sum(nil)),
		sha1Hex:   hex.EncodeToString(hSHA1.Sum(nil)),
		md510MHex: hex.EncodeToString(h10M.Sum(nil)),
	}, nil
}

// uploadChunked uploads a file >= LargeFileThreshold via the 4-step COS flow:
// 1) upload_prepare -> 2) PUT part to COS -> 3) upload_part_finish -> 4) complete (/files).
func (c *Client) uploadChunked(ctx context.Context, target ReplyTarget, fileType MediaFileType, localPath string, fileSize int64) (*UploadResult, error) {
	hashes, err := computeFileHashes(localPath)
	if err != nil {
		return nil, err
	}
	cacheKey := uploadCacheKey(target, fileType, hashes.md5Hex)
	if c.Cache != nil {
		if fi, ok := c.Cache.Get(cacheKey); ok {
			return &UploadResult{FileInfo: fi}, nil
		}
	}

	fileName := sanitizeFileName(filepath.Base(localPath))
	prepReq := map[string]any{
		"file_type": int(fileType),
		"file_name": fileName,
		"file_size": fileSize,
		"md5":       hashes.md5Hex,
		"sha1":      hashes.sha1Hex,
		"md5_10m":   hashes.md510MHex,
	}
	var prep struct {
		UploadID    string `json:"upload_id"`
		BlockSize   int64  `json:"block_size"`
		Concurrency int    `json:"concurrency"`
		Parts       []struct {
			Index        int    `json:"index"`
			PresignedURL string `json:"presigned_url"`
		} `json:"parts"`
	}
	if err := c.doJSON(ctx, http.MethodPost, uploadPreparePath(target.Scope, target.TargetID), prepReq, &prep); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.BizCode == uploadPrepareQuotaCode {
			return nil, fmt.Errorf("%w: %s", ErrUploadDailyLimitExceeded, apiErr.BizMessage)
		}
		return nil, err
	}
	if prep.UploadID == "" || prep.BlockSize <= 0 || len(prep.Parts) == 0 {
		return nil, errors.New("qq upload_prepare returned incomplete metadata")
	}

	conc := prep.Concurrency
	if conc <= 0 {
		conc = 1
	}
	if conc > maxChunkedConcurrency {
		conc = maxChunkedConcurrency
	}

	f, err := os.Open(localPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup
	errCh := make(chan error, len(prep.Parts))

	for _, part := range prep.Parts {
		part := part
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()

			offset := int64(part.Index-1) * prep.BlockSize
			if offset < 0 {
				offset = 0
			}
			length := prep.BlockSize
			if offset+length > fileSize {
				length = fileSize - offset
			}
			if length <= 0 {
				return
			}

			pctx, pcancel := context.WithTimeout(ctx, partPutTimeout)
			defer pcancel()

			etag, err := c.putCOSPart(pctx, part.PresignedURL, io.NewSectionReader(f, offset, length), length)
			if err != nil {
				errCh <- err
				return
			}
			finishBody := map[string]any{
				"upload_id":  prep.UploadID,
				"part_index": part.Index,
				"etag":       etag,
			}
			var finErr error
			for attempt := 0; attempt < smallUploadRetryAttempts; attempt++ {
				finErr = c.doJSON(pctx, http.MethodPost, uploadPartFinishPath(target.Scope, target.TargetID), finishBody, nil)
				if finErr == nil {
					break
				}
				t := time.NewTimer(time.Second << attempt)
				select {
				case <-pctx.Done():
					t.Stop()
					errCh <- pctx.Err()
					return
				case <-t.C:
				}
			}
			if finErr != nil {
				errCh <- finErr
			}
		}()
	}

	wg.Wait()
	close(errCh)
	for e := range errCh {
		if e != nil {
			return nil, e
		}
	}

	completeBody := map[string]any{
		"file_type":    int(fileType),
		"upload_id":    prep.UploadID,
		"srv_send_msg": false,
	}
	if fileType == MediaFile {
		completeBody["file_name"] = fileName
	}
	var res UploadResult
	if err := c.doJSON(ctx, http.MethodPost, mediaUploadPath(target.Scope, target.TargetID), completeBody, &res); err != nil {
		return nil, err
	}
	if c.Cache != nil && res.FileInfo != "" {
		ttl := time.Duration(res.TTL) * time.Second
		if ttl <= 0 {
			ttl = 24 * time.Hour
		}
		c.Cache.Set(cacheKey, res.FileInfo, ttl)
	}
	return &res, nil
}

func (c *Client) putCOSPart(ctx context.Context, presignedURL string, body io.Reader, length int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, presignedURL, body)
	if err != nil {
		return "", err
	}
	req.ContentLength = length
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("qq COS PUT part failed: HTTP %d", resp.StatusCode)
	}
	return strings.Trim(resp.Header.Get("ETag"), `"`), nil
}
