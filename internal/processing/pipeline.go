package processing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"mar-backend/internal/storage"
)

const documentVersion = "document-v1"
const csvDocumentVersion = "document-csv-v2"
const transcriptVersion = "transcript-v2"
const imageVersion = "image-v3"
const videoVersion = "video-v3"
const visualImageVersion = "image-v4-siglip"
const visualVideoVersion = "video-v4-siglip"
const batchSize = 8
const maxFragments = 3000
const checkpointLimit = 24 << 20

type Fragment struct {
	FigureObservation bool      `json:"figure_observation,omitempty"`
	VisualVector      []float32 `json:"visual_vector,omitempty"`
	Text              string    `json:"text"`
	Page              int       `json:"page,omitempty"`
	Pages             []int     `json:"pages,omitempty"`
	Section           string    `json:"section,omitempty"`
	Sheet             string    `json:"sheet,omitempty"`
	Cells             string    `json:"cells,omitempty"`
	StartMS           *int64    `json:"start_ms,omitempty"`
	EndMS             *int64    `json:"end_ms,omitempty"`
}

type Failure struct {
	Code      string
	Permanent bool
	Err       error
}

func (f *Failure) Error() string { return fmt.Sprintf("%s: %v", f.Code, f.Err) }
func (f *Failure) Unwrap() error { return f.Err }

type Pipeline struct {
	VideoVision      bool
	VisualCollection string
	Objects          storage.ObjectStore
	Resources        storage.ResourceIndexAccess
	Originals        storage.OriginalReader
	Vectors          storage.TenantVectorStore
	Extract          Extractor
	Embed            Embedder
	RawContainer     string
	DerivedContainer string
	Collection       string
	ModelRevision    string
	Index            *IndexClient
}

func (p *Pipeline) indexVersion(extractionVersion string) string {
	return extractionVersion + ":" + p.ModelRevision
}

// MediaPipeline returns the pipeline for an audio or video type accepted for transcription.
func MediaPipeline(contentType string) string {
	switch contentType {
	case "application/ogg", "audio/aiff", "audio/flac", "audio/mpeg", "audio/mp4", "audio/ogg",
		"audio/wav", "audio/wave", "audio/webm", "audio/x-wav":
		return "audio"
	case "video/avi", "video/mp4", "video/quicktime", "video/webm", "video/x-matroska":
		return "video"
	}
	return ""
}

func SupportedImage(contentType string) bool {
	return contentType == "image/jpeg" || contentType == "image/png"
}

func Supported(contentType string) bool {
	switch strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0])) {
	case "application/pdf", "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"text/plain", "text/markdown", "text/csv":
		return true
	}
	return false
}

// Run checkpoints extraction and each embedding batch before moving to the
// next dependency. Acknowledged and ambiguous Qdrant writes are safe to repeat.
func (p *Pipeline) Run(ctx context.Context, resource storage.Resource, stage func(string, int32) error) error {
	fragments, err := p.prepare(ctx, resource, stage)
	if err != nil {
		return err
	}
	version, _ := p.extraction(resource)
	if err := p.writeIndex(ctx, resource, version, fragments, stage); err != nil {
		return err
	}
	if err := stage("publishing", 95); err != nil {
		return err
	}
	return p.publish(ctx, resource, p.indexVersion(version), "", nil)
}

func (p *Pipeline) extraction(resource storage.Resource) (string, string) {
	media := MediaPipeline(resource.ContentType) != ""
	image := SupportedImage(resource.ContentType)
	extractionVersion, extractionStage := documentVersion, "extracting"
	if TextContentType(resource.FileName, resource.ContentType) == "text/csv" {
		extractionVersion = csvDocumentVersion
	} else if media {
		extractionVersion, extractionStage = transcriptVersion, "transcribing"
		if p.VideoVision && MediaPipeline(resource.ContentType) == "video" {
			extractionVersion = videoVersion
		}
	} else if image {
		extractionVersion, extractionStage = imageVersion, "analyzing_image"
	}
	if p.VisualCollection != "" {
		switch extractionVersion {
		case imageVersion:
			extractionVersion = visualImageVersion
		case videoVersion:
			extractionVersion = visualVideoVersion
		}
	}
	return extractionVersion, extractionStage
}

// Prepare stores the extraction checkpoint for the index service to consume.
func (p *Pipeline) Prepare(ctx context.Context, resource storage.Resource, stage func(string, int32) error) error {
	_, err := p.prepare(ctx, resource, stage)
	return err
}

func (p *Pipeline) prepare(ctx context.Context, resource storage.Resource, stage func(string, int32) error) ([]Fragment, error) {
	if err := storage.ValidateTenantID(resource.TenantID); err != nil {
		return nil, err
	}
	version, extractionStage := p.extraction(resource)
	media := MediaPipeline(resource.ContentType) != ""
	image := SupportedImage(resource.ContentType)
	path := checkpointRoot(resource, version) + "/fragments.json"
	if err := stage(extractionStage, 10); err != nil {
		return nil, err
	}
	var fragments []Fragment
	hit, err := readCheckpoint(ctx, p.Objects, p.DerivedContainer, path, &fragments)
	if err != nil {
		return nil, failed("extraction_checkpoint", err)
	}
	if !hit {
		source, err := storage.OpenOriginal(ctx, p.Originals, p.Objects, p.RawContainer, resource)
		if err != nil {
			return nil, &Failure{"original_read_failed", errors.Is(err, storage.ErrNotFound), err}
		}
		fragments, err = p.Extract.Extract(ctx, resource, source.Body)
		_ = source.Body.Close()
		if err != nil {
			var remote *RemoteError
			if errors.As(err, &remote) && remote.Permanent {
				code := "document_rejected"
				if media {
					code = "media_rejected"
				} else if image {
					code = "image_rejected"
				}
				switch remote.Code {
				case "no_extractable_text", "document_integrity_error", "document_too_large",
					"too_many_fragments", "too_many_cells", "invalid_document_format",
					"office_archive_too_large", "invalid_office_document", "document_conversion_failed",
					"no_audio_track", "no_speech_detected", "invalid_media_format", "media_duration_exceeded",
					"media_integrity_error", "media_too_large", "truncated_media",
					"image_integrity_error", "image_too_large", "truncated_image", "image_dimensions_exceeded", "invalid_image_format":
					code = remote.Code
				}
				return nil, &Failure{code, true, err}
			}
			return nil, failed("extraction_unavailable", err)
		}
		if err := validateFragments(fragments, media); err != nil {
			code := "invalid_document_fragments"
			if media {
				code = "invalid_transcript_fragments"
			} else if image {
				code = "invalid_image_fragments"
			}
			return nil, &Failure{code, true, err}
		}
		if err := writeCheckpoint(ctx, p.Objects, p.DerivedContainer, path, fragments, &fragments); err != nil {
			return nil, failed("extraction_checkpoint", err)
		}
	}
	if err := validateFragments(fragments, media); err != nil {
		return nil, failed("extraction_checkpoint", err)
	}
	return fragments, nil
}

func (p *Pipeline) writeIndex(ctx context.Context, resource storage.Resource, extractionVersion string, fragments []Fragment, stage func(string, int32) error) error {
	media := MediaPipeline(resource.ContentType) != ""
	indexVersion := p.indexVersion(extractionVersion)
	root := checkpointRoot(resource, extractionVersion)
	path := root + "/fragments.json"
	for start := 0; start < len(fragments); start += batchSize {
		end := min(start+batchSize, len(fragments))
		batch := fragments[start:end]
		progress := int32(25 + start*65/len(fragments))
		if err := stage("embedding", progress); err != nil {
			return err
		}
		var vectors [][]float32
		batchPath := fmt.Sprintf("%s/%s/%06d.json", root, p.ModelRevision, start)
		hit, err := readCheckpoint(ctx, p.Objects, p.DerivedContainer, batchPath, &vectors)
		if err != nil {
			return failed("embedding_checkpoint", err)
		}
		if !hit {
			texts := make([]string, len(batch))
			for i, fragment := range batch {
				texts[i] = fragment.Text
				if fragment.Section != "" {
					texts[i] = fragment.Section + "\n" + texts[i]
				}
				if fragment.Sheet != "" {
					texts[i] = fragment.Sheet + "\n" + texts[i]
				}
			}
			vectors, err = p.Embed.Embed(ctx, texts)
			if err != nil {
				return failed("embedding_unavailable", err)
			}
			if err := validateVectors(vectors, len(batch)); err != nil {
				return failed("embedding_response_invalid", err)
			}
			if err := writeCheckpoint(ctx, p.Objects, p.DerivedContainer, batchPath, vectors, &vectors); err != nil {
				return failed("embedding_checkpoint", err)
			}
		}
		if err := validateVectors(vectors, len(batch)); err != nil {
			return failed("embedding_checkpoint", err)
		}
		if err := stage("indexing", progress); err != nil {
			return err
		}
		points := make([]storage.VectorPoint, len(batch))
		for i, fragment := range batch {
			id := storage.DeterministicPointID("document", resource.TenantID, resource.ResourceID, indexVersion, strconv.Itoa(start+i))
			pages := make([]any, len(fragment.Pages))
			for i, page := range fragment.Pages {
				pages[i] = page
			}
			points[i] = storage.VectorPoint{ID: id, Vectors: map[string][]float32{"dense": vectors[i]},
				Payload: map[string]any{
					storage.FieldTenantID: resource.TenantID, storage.FieldResourceID: resource.ResourceID,
					storage.FieldFragmentID: id, storage.FieldContentType: resource.ContentType,
					storage.FieldOriginalBlobPath: resource.BlobPath, storage.FieldDerivedBlobPath: path,
					storage.FieldModelName: modelName, storage.FieldModelVersion: p.ModelRevision,
					storage.FieldSchemaVersion: storage.PayloadSchemaVersion, storage.FieldIndexVersion: indexVersion,
					"text": fragment.Text, storage.FieldPageNumber: fragment.Page, "pages": pages,
					storage.FieldSection: fragment.Section, "sheet": fragment.Sheet, "cells": fragment.Cells,
				}}
			if media {
				points[i].Payload[storage.FieldTimestampStart] = *fragment.StartMS
				points[i].Payload[storage.FieldTimestampEnd] = *fragment.EndMS
			}
		}
		if err := p.Vectors.Upsert(ctx, resource.TenantID, p.Collection, points); err != nil {
			return failed("index_unavailable", err)
		}
		if p.VisualCollection != "" {
			var visual []storage.VectorPoint
			for i, fragment := range batch {
				if len(fragment.VisualVector) == 0 {
					continue
				}
				if !validVisualVector(fragment.VisualVector) {
					return failed("invalid_visual_embedding", errors.New("invalid visual vector"))
				}
				point := points[i]
				point.Vectors = map[string][]float32{"dense": fragment.VisualVector}
				point.Payload[storage.FieldModelName] = visualModel
				point.Payload[storage.FieldModelVersion] = visualRevision
				visual = append(visual, point)
			}
			if len(visual) > 0 {
				if err := p.Vectors.Upsert(ctx, resource.TenantID, p.VisualCollection, visual); err != nil {
					return failed("visual_index_unavailable", err)
				}
			}
		}
	}

	return nil
}

func (p *Pipeline) publish(ctx context.Context, resource storage.Resource, indexVersion, generation string, authorize func(context.Context) error) error {
	for range 5 {
		current, err := p.Resources.Get(ctx, resource.TenantID, resource.ResourceID)
		if err != nil {
			return failed("publish_resource", err)
		}
		if current.ContentHash != resource.ContentHash {
			return &Failure{"resource_changed", true, errors.New("the resource original changed")}
		}
		if current.Status == storage.ResourceProcessed && current.IndexVersion == indexVersion && current.IndexGeneration >= generation {
			return nil
		}
		if current.IndexGeneration > generation {
			return &Failure{"index_publication_superseded", true, storage.ErrConflict}
		}
		if authorize != nil {
			if err := authorize(ctx); err != nil {
				return err
			}
		}
		current.Status, current.IndexVersion = storage.ResourceProcessed, indexVersion
		current.IndexGeneration = generation
		_, err = p.Resources.Update(ctx, current, current.ETag)
		if !errors.Is(err, storage.ErrConflict) {
			if err != nil {
				return failed("publish_resource", err)
			}
			return nil
		}
	}
	return failed("publish_conflict", storage.ErrConflict)
}

func checkpointRoot(resource storage.Resource, version string) string {
	return strings.TrimSuffix(resource.BlobPath, "/original") + "/" + version + "/" + resource.ContentHash
}

func failed(code string, err error) *Failure { return &Failure{Code: code, Err: err} }

func validateFragments(fragments []Fragment, media bool) error {
	if len(fragments) == 0 || len(fragments) > maxFragments {
		return errors.New("document without text or with too many fragments")
	}
	for _, fragment := range fragments {
		if strings.TrimSpace(fragment.Text) == "" || len(fragment.Text) > 4800 || len(fragment.Section) > 2048 ||
			len(fragment.Sheet) > 256 || len(fragment.Cells) > 128 || fragment.Page < 0 || len(fragment.Pages) > 200 {
			return errors.New("fragment out of bounds")
		}
		if media {
			if fragment.StartMS == nil || fragment.EndMS == nil || *fragment.StartMS < 0 || *fragment.EndMS <= *fragment.StartMS {
				return errors.New("invalid transcript interval")
			}
		}
		for _, page := range fragment.Pages {
			if page < 1 || page > 200 {
				return errors.New("page reference out of bounds")
			}
		}
	}
	return nil
}

func readCheckpoint[T any](ctx context.Context, objects storage.ObjectStore, container, name string, target *T) (bool, error) {
	object, err := objects.Get(ctx, container, name)
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer object.Body.Close()
	data, err := io.ReadAll(io.LimitReader(object.Body, checkpointLimit+1))
	if err != nil {
		return false, err
	}
	if len(data) > checkpointLimit {
		return false, errors.New("checkpoint exceeds the limit")
	}
	digest := sha256.Sum256(data)
	if expected := object.Info.Metadata["content_sha256"]; expected != "" && expected != hex.EncodeToString(digest[:]) {
		return false, errors.New("checkpoint SHA-256 does not match")
	}
	return true, json.Unmarshal(data, target)
}

func writeCheckpoint[T any](ctx context.Context, objects storage.ObjectStore, container, name string, value T, target *T) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(body) > checkpointLimit {
		return errors.New("checkpoint exceeds the limit")
	}
	digest := sha256.Sum256(body)
	_, err = objects.Put(ctx, storage.PutObjectInput{
		Container: container, Name: name, Body: bytes.NewReader(body), Size: int64(len(body)),
		ContentType: "application/json", ContentHash: hex.EncodeToString(digest[:]), IfNoneMatch: true,
	})
	if !errors.Is(err, storage.ErrPreconditionFailed) {
		return err
	}
	// Another worker committed the canonical checkpoint first. Use its value.
	hit, err := readCheckpoint(ctx, objects, container, name, target)
	if err != nil {
		return err
	}
	if !hit {
		return storage.ErrNotFound
	}
	return nil
}
