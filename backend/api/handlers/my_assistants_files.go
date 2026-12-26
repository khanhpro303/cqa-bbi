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
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/fileread"
)

// The files of one task are downloaded and read while the person waits for the
// reply: in sentFilesTime at most, and early enough to leave the turn
// sentFilesReserve to give the work and say so. An agent that calls over HTTP
// does not tell when its turn ends: it gets sentFilesBlind.
const (
	sentFilesTime    = 20 * time.Second
	sentFilesReserve = 12 * time.Second
	sentFilesBlind   = 10 * time.Second
)

func sentFilesBy(ctx context.Context) time.Time {
	now := time.Now()
	end, ok := ctx.Deadline()
	if !ok {
		return now.Add(sentFilesBlind)
	}
	if by := now.Add(sentFilesTime); by.Before(end.Add(-sentFilesReserve)) {
		return by
	}
	return end.Add(-sentFilesReserve)
}

var errSentFilesSlow = assistantRefusal{"files_too_slow", "Chưa giao việc: tải và đọc file chưa xong trong thời gian trả lời một tin. Nhờ người dùng nhắn lại để thử lần nữa, bớt file, hoặc giao việc kèm file trên trang Trợ lý của tôi."}

// readSentFile downloads a file from Zalo's own hosts.
var readSentFile = channels.NewPersonalZaloAttachmentArchive("").ReadSource

// personalZaloSentFiles has the files of a 1:1 turn on personal Zalo and the
// sender's chat; no files unless the sender is a member.
func personalZaloSentFiles(ctx context.Context, req personalZaloChatbotRequest) (agents.PersonalChat, []models.WorkAttachmentSource, error) {
	files := casework.NormalizeAttachments(personalZaloWorkAttachments(req))
	if len(files) == 0 || req.ThreadType != personalZaloThreadUser || req.SenderID != req.ThreadID {
		return agents.PersonalChat{}, nil, nil
	}
	userID, err := personalZaloAssistantsUser(ctx, req)
	if err != nil || userID == "" {
		return agents.PersonalChat{}, nil, err
	}
	return agents.PersonalChat{TenantID: req.TenantID, ChannelID: req.ChannelID, SenderID: req.SenderID, UserID: userID}, files, nil
}

// claimPersonalZaloSentFiles records, as a message arrives, whose its files
// are (agents.ClaimSentFiles): the bot may answer it later, together with the
// next ones. A failure is only logged.
func claimPersonalZaloSentFiles(ctx context.Context, req personalZaloChatbotRequest) {
	chat, files, err := personalZaloSentFiles(ctx, req)
	if err == nil {
		err = agents.ClaimSentFiles(ctx, chat, files)
	}
	if err != nil {
		log.Printf("[my-assistants] channel %s: record who sent files: %v", req.ChannelID, err)
	}
}

// notePersonalZaloSentFiles remembers the files of the turn the bot is about
// to answer, as Chatbot or as Internbot, for the sender's assistants
// (agents.NoteSentFiles). The turn is answered all the same after a failure,
// but is shown no files.
func notePersonalZaloSentFiles(ctx context.Context, req *personalZaloChatbotRequest) {
	chat, files, err := personalZaloSentFiles(ctx, *req)
	if err == nil {
		err = agents.NoteSentFiles(ctx, chat, dongNghiepTurnID(*req), files, func(messageID string) time.Time {
			for _, message := range req.InternbotTurnMessages {
				if message.MessageID == messageID && !message.SentAt.IsZero() {
					return message.SentAt
				}
			}
			return req.SentAt
		})
	}
	if err != nil {
		req.sentFilesLost = true
		log.Printf("[my-assistants] channel %s: remember sent files: %v", req.ChannelID, err)
	}
}

// sentFiles downloads, before by, the files with these IDs that the person
// sent here.
func (a assistantChat) sentFiles(ctx context.Context, ids []string, by time.Time) ([]agenttask.GivenFile, error) {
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
	ctx, cancel := context.WithDeadline(ctx, by)
	defer cancel()
	out := make([]agenttask.GivenFile, len(picked))
	downloads, ctx := errgroup.WithContext(ctx)
	photos := 0
	for i, f := range picked {
		if f.Photo {
			photos++
		}
		photo := photos
		downloads.Go(func() error {
			data, err := readSentFile(ctx, f.URL, agenttask.MaxFileBytes)
			if !time.Now().Before(by) {
				return errSentFilesSlow
			}
			if err != nil {
				log.Printf("[my-assistants] channel %s: download sent file %s: %v", a.chat.ChannelID, f.ID, err)
				return assistantRefusal{"file_unavailable", fmt.Sprintf("Chưa tải được %s từ Zalo: file lớn hơn %d MB, Zalo không còn giữ, hoặc Zalo đang lỗi. Nhờ người dùng gửi lại, hoặc giao việc kèm file trên trang Trợ lý của tôi.",
					sentFileName(f), agenttask.MaxFileBytes>>20)}
			}
			out[i] = agenttask.GivenFile{Name: f.Name, Data: data}
			if f.Photo {
				out[i].Name = fmt.Sprintf("Ảnh Zalo %d%s", photo, photoExtension(data))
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

// photoExtension names a photo after what it is: Zalo gives it no name. It is
// "" for a kind no assistant reads.
func photoExtension(data []byte) string {
	switch http.DetectContentType(data) {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	}
	return ""
}

// givenFileRefusal explains a file no assistant can read; nil for another
// error.
func givenFileRefusal(err error) *assistantRefusal {
	var file *agenttask.GivenFileError
	if !errors.As(err, &file) {
		return nil
	}
	reason := file.Reason.Message
	if errors.Is(file.Reason, fileread.ErrType) {
		// An assistant reads the web pages its team makes, not one sent to it.
		reason = "loại file này chưa đọc được (đọc được: PDF, ảnh JPG, PNG, WebP, Word .docx, Excel .xlsx, CSV, TXT, MD)"
	}
	return &assistantRefusal{"file_refused", "Chưa giao việc, vì không dùng được file " + file.Name + ": " + reason + "."}
}
