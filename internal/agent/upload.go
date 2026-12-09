package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
)

const uploadLimit = 20 << 20

type uploadInput struct {
	Path string `json:"path"`
}
type uploadResult struct {
	FileID string `json:"fileId"`
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

func (c *Client) Upload(ctx context.Context, path string) (uploadResult, error) {
	var result uploadResult
	if !filepath.IsAbs(path) {
		return result, fmt.Errorf("provide an absolute file path")
	}
	f, err := openUploadFile(path)
	if err != nil {
		return result, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return result, fmt.Errorf("uploads require a regular file")
	}
	if info.Size() > uploadLimit {
		return result, fmt.Errorf("uploads must be at most 20 MiB")
	}
	token, _, err := clientToken(c.DataDir)
	if err != nil {
		return result, err
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	multipartWriter := multipart.NewWriter(writer)
	done := make(chan error, 1)
	go func() {
		part, e := multipartWriter.CreateFormFile("file", filepath.Base(path))
		var n int64
		if e == nil {
			n, e = io.Copy(part, io.LimitReader(f, uploadLimit+1))
		}
		if e == nil && n > uploadLimit {
			e = fmt.Errorf("uploads must be at most 20 MiB")
		}
		if e == nil {
			e = multipartWriter.Close()
		}
		_ = writer.CloseWithError(e)
		done <- e
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint+"/api/uploads", reader)
	if err != nil {
		reader.CloseWithError(err)
		<-done
		return result, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Aperture-Client", c.Owner)
	req.Header.Set("Content-Type", multipartWriter.FormDataContentType())
	response, err := c.http.Do(req)
	if err != nil {
		reader.CloseWithError(err)
		streamErr := <-done
		if streamErr != nil {
			return result, streamErr
		}
		return result, fmt.Errorf("the upload did not reach the local workspace")
	}
	defer response.Body.Close()
	reader.Close()
	streamErr := <-done
	if response.StatusCode == http.StatusUnauthorized {
		rejected := &requestError{status: http.StatusUnauthorized, code: "auth_required", message: "Reconnect this client.", fingerprint: credentialFingerprint(token)}
		c.grantMu.Lock()
		purgeErr := c.purgeRejectedGrants(context.WithoutCancel(ctx), rejected.fingerprint)
		c.grantMu.Unlock()
		return result, errors.Join(rejected, purgeErr)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return result, fmt.Errorf("upload rejected by workspace (%d)", response.StatusCode)
	}
	if streamErr != nil {
		return result, streamErr
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&result); err != nil {
		return result, fmt.Errorf("the workspace returned an invalid upload result")
	}
	if result.FileID == "" {
		return result, fmt.Errorf("the workspace returned no fileId")
	}
	return result, nil
}
