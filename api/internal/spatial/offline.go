package spatial

import (
	"context"
	"errors"
	"io"
	"os"
)

// Do not inherit worker credentials or GDAL configuration. Reference discovery
// and transformation both read local files acquired under provider policy.
func offlineGDALEnv() []string {
	return []string{
		"GDAL_CONFIG_FILE=" + os.DevNull,
		"PROJ_NETWORK=OFF", "GDAL_PAM_ENABLED=NO", "LC_ALL=C",
		"GML_SKIP_RESOLVE_ELEMS=ALL", "GML_DOWNLOAD_SCHEMA=NO",
		"GML_DOWNLOAD_WFS_SCHEMA=NO", "GML_USE_SCHEMA_IMPORT=NO", "GML_EXPOSE_GML_ID=YES",
	}
}

// CopyDataset stages only the verified byte range in a private working directory.
// The caller removes that directory, including partial writes, on every outcome.
func CopyDataset(ctx context.Context, file io.ReaderAt, size int64, destination string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if size <= 0 {
		return ErrDatasetSelection
	}
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, cancelReader{ctx, io.NewSectionReader(file, 0, size)})
	if copyErr == nil && n != size {
		copyErr = io.ErrUnexpectedEOF
	}
	return errors.Join(copyErr, out.Close(), ctx.Err())
}
