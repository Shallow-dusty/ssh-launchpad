package launchpad

import (
	"context"

	"github.com/Shallow-dusty/ssh-launchpad/internal/verifieddownload"
)

type DownloadRequest = verifieddownload.DownloadRequest
type DownloadSource = verifieddownload.DownloadSource

func DownloadVerified(ctx context.Context, req DownloadRequest, progress func(received, total int64)) error {
	return verifieddownload.DownloadVerified(ctx, req, progress)
}

func DownloadWithFallback(ctx context.Context, req DownloadRequest, sources []DownloadSource, progress func(received, total int64)) (string, error) {
	return verifieddownload.DownloadWithFallback(ctx, req, sources, progress)
}

func FileSHA256(path string) (string, error) { return verifieddownload.FileSHA256(path) }
