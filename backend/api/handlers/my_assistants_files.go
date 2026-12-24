package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
)

// sentFilesTimeout bounds the download of the files of one task: the person
// waits for the reply, and personal Zalo gives a turn 55 seconds.
const sentFilesTimeout = 20 * time.Second

// readSentFile downloads a file from Zalo's own hosts.
var readSentFile = channels.NewPersonalZaloAttachmentArchive("").ReadSource

// notePersonalZaloSentFiles remembers the files of a 1:1 message on personal
// Zalo for the sender's assistants (agents.NoteSentFiles), in Chatbot and
// Internbot mode alike. It never holds up the reply.
func notePersonalZaloSentFiles(ctx context.Context, req personalZaloChatbotRequest) {
	files := casework.NormalizeAttachments(personalZaloWorkAttachments(req))
	if len(files) == 0 || req.ThreadType != personalZaloThreadUser || req.SenderID != req.ThreadID {
		return
	}
	userID, err := personalZaloAssistantsUser(ctx, req)
	if err == nil {
		err = agents.NoteSentFiles(ctx, agents.PersonalChat{TenantID: req.TenantID, ChannelID: req.ChannelID, SenderID: req.SenderID, UserID: userID}, req.MessageID, files)
	}
	if err != nil {
		log.Printf("[my-assistants] channel %s: remember sent files: %v", req.ChannelID, err)
	}
}

// sentFiles downloads the files with these IDs that the person sent here.
func (a assistantChat) sentFiles(ctx context.Context, ids []string) ([]agenttask.GivenFile, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	sent, err := a.chat.SentFiles(ctx)
	if err != nil {
		return nil, err
	}
	var picked []agents.SentFile
	for _, id := range ids {
		i := slices.IndexFunc(sent, func(f agents.SentFile) bool { return f.ID == strings.TrimSpace(id) })
		if i < 0 {
			return nil, assistantRefusal{"file_not_found", "Không có file mã \"" + id + "\" trong các file người đang chat gửi vào đây 24 giờ qua. Chỉ dùng mã trong <file_vua_gui>; không thấy file họ nói tới thì nhờ họ gửi lại vào chat này."}
		}
		if !slices.Contains(picked, sent[i]) {
			picked = append(picked, sent[i])
		}
	}
	if len(picked) > agenttask.MaxGivenFiles {
		return nil, assistantRefusal{"too_many_files", fmt.Sprintf("Mỗi việc kèm tối đa %d file: hỏi người dùng bỏ file nào, hoặc chia thành nhiều việc.", agenttask.MaxGivenFiles)}
	}
	ctx, cancel := context.WithTimeout(ctx, sentFilesTimeout)
	defer cancel()
	out := make([]agenttask.GivenFile, len(picked))
	var downloads errgroup.Group
	for i, f := range picked {
		downloads.Go(func() error {
			data, err := readSentFile(ctx, f.URL, agenttask.MaxFileBytes)
			if err != nil {
				return assistantRefusal{"file_unavailable", fmt.Sprintf("Chưa tải được %s từ Zalo: file lớn hơn %d MB, hoặc Zalo không còn giữ. Nhờ người dùng gửi lại, hoặc giao việc kèm file trên trang Trợ lý của tôi.",
					sentFileName(f), agenttask.MaxFileBytes>>20)}
			}
			out[i] = agenttask.GivenFile{Name: f.Name, Data: data}
			if f.Photo {
				out[i].Name = fmt.Sprintf("Ảnh Zalo %d%s", i+1, photoExtension(data))
			}
			return nil
		})
	}
	return out, downloads.Wait()
}

func sentFileName(f agents.SentFile) string {
	if f.Photo {
		return "ảnh"
	}
	return "file \"" + f.Name + "\""
}

// photoExtension names a photo after what it is: Zalo gives it no name.
func photoExtension(data []byte) string {
	switch http.DetectContentType(data) {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	}
	return ".jpg"
}

// givenFileRefusal explains a file no assistant can read; nil for another
// error.
func givenFileRefusal(err error) *assistantRefusal {
	var file *agenttask.GivenFileError
	if !errors.As(err, &file) {
		return nil
	}
	return &assistantRefusal{"file_refused", "Chưa giao việc, vì không dùng được file " + file.Error() + "."}
}
