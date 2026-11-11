package pingroom

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
)

// AttachmentsService uploads, reads and discards private files that a Ping or
// Question can carry. Get it from Client.Attachments.
//
// Upload first, then pass the returned ids to Client.Broadcast or
// QuestionsService.Ask as AttachmentIDs. Bytes never travel inside a JSON Ping
// body. An upload that is never attached expires on its own after 24 hours.
// Each file must be 1 byte to 5 MiB with an md, pdf, html, txt, jpg, jpeg, png
// or zip filename; a Ping or Question accepts at most four ids.
//
// Uploading requires the bound account to hold Pro (the API answers 402
// pro_required otherwise). Reading and deleting are not gated.
type AttachmentsService struct{ c *core }

// UploadAttachmentInput is a file to upload.
type UploadAttachmentInput struct {
	// Filename is the display filename. Its extension must be one of md, pdf,
	// html, txt, jpg, jpeg, png or zip.
	Filename string
	// Content is the file's bytes: 1 byte to 5 MiB.
	Content []byte
	// ContentType is the type sent with the multipart part
	// (default application/octet-stream).
	ContentType string
}

// ZipManifestEntry is one row of a zip attachment's listing.
type ZipManifestEntry struct {
	Name string `json:"name"`
	// SizeBytes is nil when the archive declared no size, or declared a ZIP64 sentinel.
	SizeBytes   *int64 `json:"size_bytes"`
	IsDirectory bool   `json:"is_directory"`
}

// ZipManifest is a zip attachment's contents as recorded at upload. It is
// bounded server-side, so Entries may be shorter than TotalEntries.
type ZipManifest struct {
	Entries      []ZipManifestEntry `json:"entries"`
	TotalEntries int                `json:"total_entries"`
	Truncated    bool               `json:"truncated"`
	// TotalUncompressedBytes is the sum of the sizes the archive DECLARES.
	// Nothing verifies or expands them.
	TotalUncompressedBytes int64 `json:"total_uncompressed_bytes"`
}

// Upload uploads one file and returns the id a send can claim. A file over 5
// MiB fails locally with CodeAttachmentTooLarge (Status 413) before any bytes
// travel.
func (s *AttachmentsService) Upload(ctx context.Context, in UploadAttachmentInput) (*Attachment, error) {
	if err := requireNonEmpty(in.Filename, "Filename"); err != nil {
		return nil, err
	}
	// The server answers an oversized body with 413 before reading it; refuse
	// locally so no bytes travel for a file that can never be accepted.
	if len(in.Content) > MaxAttachmentBytes {
		return nil, &Error{Status: 413, Code: CodeAttachmentTooLarge, Message: "Attachments are at most 5 MiB each."}
	}

	contentType := in.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": in.Filename})},
		"Content-Type":        {contentType},
	})
	if err == nil {
		_, err = part.Write(in.Content)
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		return nil, invalidRequest("The upload could not be encoded: %v", err)
	}

	raw, err := s.c.call(ctx, request{
		method:        http.MethodPost,
		path:          "/api/agent/attachments",
		multipartBody: buf.Bytes(),
		multipartType: w.FormDataContentType(),
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Attachment *Attachment `json:"attachment"`
	}
	if err := decodeObject(raw, &out); err != nil {
		return nil, err
	}
	if out.Attachment == nil {
		return nil, invalidSuccessResponse(200, "an object with an `attachment`", raw)
	}
	return out.Attachment, nil
}

// AttachmentContent is the undecoded bytes of an attachment. The caller must close Body.
type AttachmentContent struct {
	// Body streams the file. Close it when done. The SDK's request deadline
	// covers only the response headers; bound the read with your context.
	Body io.ReadCloser
	// ContentType is the Content-Type header of the answer.
	ContentType string
	// ContentLength is the Content-Length header, or -1 when unknown.
	ContentLength int64
	// Header is the full response header.
	Header http.Header
}

// Content returns the raw bytes of an attachment this credential is allowed to
// see, as a stream. A refusal (404, 403, 429, ...) is an *Error, never an
// error body read as content. The caller must close the returned Body.
func (s *AttachmentsService) Content(ctx context.Context, attachmentID string) (*AttachmentContent, error) {
	if err := requireNonEmpty(attachmentID, "attachmentID"); err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/attachments/", attachmentID, "/content")
	if err != nil {
		return nil, err
	}
	res, err := s.c.callRaw(ctx, request{method: http.MethodGet, path: path})
	if err != nil {
		return nil, err
	}
	length := int64(-1)
	if n, err := strconv.ParseInt(res.header.Get("Content-Length"), 10, 64); err == nil && n >= 0 {
		length = n
	}
	return &AttachmentContent{
		Body:          res.stream,
		ContentType:   res.header.Get("Content-Type"),
		ContentLength: length,
		Header:        res.header,
	}, nil
}

// Manifest returns the listing of a zip's contents, recorded when it was
// uploaded. It returns (nil, nil) for a non-archive, and for an archive whose
// central directory did not parse. Nothing decompresses the file to produce
// this, so the declared sizes are what the archive claims, not verified output.
func (s *AttachmentsService) Manifest(ctx context.Context, attachmentID string) (*ZipManifest, error) {
	if err := requireNonEmpty(attachmentID, "attachmentID"); err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/attachments/", attachmentID, "/manifest")
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: path})
	if err != nil {
		return nil, err
	}
	var out struct {
		Manifest *ZipManifest `json:"manifest"`
	}
	if err := decodeObject(raw, &out); err != nil {
		return nil, err
	}
	return out.Manifest, nil
}

// Delete discards an upload that has not been attached to a Ping yet.
func (s *AttachmentsService) Delete(ctx context.Context, attachmentID string) error {
	if err := requireNonEmpty(attachmentID, "attachmentID"); err != nil {
		return err
	}
	path, err := pathf("/api/agent/attachments/", attachmentID)
	if err != nil {
		return err
	}
	_, err = s.c.call(ctx, request{method: http.MethodDelete, path: path})
	return err
}
