package spatial

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// ArcGISBatchBytes targets whole-feature batches below the worker memory ceiling.
const ArcGISBatchBytes = 24 << 20

// TransformArcGISBatches bounds GDAL's in-memory ESRIJSON dataset. Only use
// for verified Atlas ArcGIS artifacts, which end with the features array.
// The caller discards all provisional output if any batch fails.
func TransformArcGISBatches(ctx context.Context, binary, dir string, file io.ReaderAt, size, limit int64, out io.Writer, repair bool) error {
	return transformArcGISBatches(ctx, binary, dir, file, size, limit, out, repair, ArcGISBatchBytes)
}

func transformArcGISBatches(ctx context.Context, binary, dir string, file io.ReaderAt, size, limit int64, out io.Writer, repair bool, batchBytes int) error {
	d := json.NewDecoder(cancelReader{ctx, io.NewSectionReader(file, 0, size)})
	if err := arcGISHeader(d); err != nil {
		return err
	}
	var prefix bytes.Buffer
	if _, err := io.CopyN(&prefix, io.NewSectionReader(file, 0, size), d.InputOffset()); err != nil {
		return err
	}
	path := filepath.Join(dir, "batch.json")
	bounded := &boundedWriter{output: out, remaining: limit}
	var batch bytes.Buffer
	flush := func() error {
		batch.WriteString("]}")
		if err := os.WriteFile(path, batch.Bytes(), 0600); err != nil {
			return err
		}
		batch.Reset()
		return transformInExtent(ctx, binary, path, "ESRIJSON", "", limit, bounded, nil, nil, transformOptions{makeValid: repair})
	}
	var feature json.RawMessage
	for d.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := d.Decode(&feature); err != nil || len(feature) == 0 || feature[0] != '{' {
			return ErrTransform
		}
		if batch.Len() > 0 && batch.Len()+len(feature) > batchBytes {
			if err := flush(); err != nil {
				return err
			}
		}
		if batch.Len() == 0 {
			batch.Write(prefix.Bytes())
		} else {
			batch.WriteByte(',')
		}
		batch.Write(feature)
	}
	if batch.Len() == 0 {
		return ErrTransform
	}
	for _, want := range []json.Delim{']', '}'} {
		if token, err := d.Token(); err != nil || token != want {
			return ErrTransform
		}
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return ErrTransform
	}
	return flush()
}

func arcGISHeader(d *json.Decoder) error {
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return ErrTransform
	}
	for d.More() {
		field, err := d.Token()
		if err != nil {
			return ErrTransform
		}
		if field == "features" {
			if token, err := d.Token(); err != nil || token != json.Delim('[') {
				return ErrTransform
			}
			return nil
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return ErrTransform
		}
	}
	return ErrTransform
}
