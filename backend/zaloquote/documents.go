package zaloquote

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

const documentBytes = 4 << 20
const maxDocuments = 2

// Document refers to an attachment on a resolved quote, scoped to the source conversation.
type Document struct {
	ConversationID string
	OASync         bool
	LocalPath      string
	URL            string
	Name           string
}

var sourceArchive = channels.NewPersonalZaloAttachmentArchive("")

// DescribeDocuments returns an excerpt for supported documents in input order.
func DescribeDocuments(ctx context.Context, tenantID string, documents []Document, allowURL func(string) bool) []string {
	out := make([]string, len(documents))
	attempts := 0
	for i, document := range documents {
		ext := strings.ToLower(filepath.Ext(document.Name))
		if attempts == maxDocuments || ctx.Err() != nil {
			break
		}
		if !slices.Contains(knowledge.SupportedExtensions, ext) {
			continue
		}
		attempts++
		data := readDocument("/var/lib/cqa/files", tenantID, document)
		if len(data) == 0 && allowURL != nil && allowURL(document.URL) {
			data, _ = sourceArchive.ReadSource(ctx, document.URL, documentBytes)
		}
		if len(data) == 0 || ((ext == ".docx" || ext == ".xlsx") && !boundedOfficeArchive(data)) {
			continue
		}
		if text, err := knowledge.ExtractText(document.Name, data); err == nil {
			out[i] = text
		}
	}
	return out
}

func readDocument(baseDir, tenantID string, document Document) []byte {
	subdirectory := channels.PersonalZaloAttachmentDirectory
	if document.OASync {
		subdirectory = ""
	}
	file, err := channels.OpenConversationAttachment(baseDir, tenantID, document.ConversationID, document.LocalPath, subdirectory, documentBytes)
	if err != nil {
		return nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, documentBytes+1))
	if err != nil || len(data) > documentBytes {
		return nil
	}
	return data
}

func boundedOfficeArchive(data []byte) bool {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(reader.File) > 256 {
		return false
	}
	var total uint64
	for _, file := range reader.File {
		if file.UncompressedSize64 > (16<<20)-total {
			return false
		}
		total += file.UncompressedSize64
	}
	return true
}
