package handlers

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestPersonalZaloDirectReplySignsEveryImage(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	req := personalZaloChatbotRequest{
		MultipleImages: true, TenantID: "tenant", ChannelID: "channel", AccountExternalID: "account",
		ThreadID: "thread", SenderID: "sender", MessageID: "message", SentAt: time.Now().UTC(),
	}
	images := []personalZaloKnowledgeImage{
		{ID: "product-one", ZaloImage: channels.ZaloImage{Data: []byte("product image")}, product: true},
		{ID: "knowledge-two", ZaloImage: channels.ZaloImage{Data: []byte("knowledge image")}},
	}
	response := gin.H{"reply": "Goby", "images": images}
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	writePersonalZaloDirectReply(context, key, req, response, personalZaloERPIdentity{ID: "staff", AgentType: "private"}, personalZaloDirectGrant{
		grantHash: "permission-hash", permission: "permission-token", agentToken: "agent-token", turnID: "fixture-turn",
	})
	if recorder.Code != 200 {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		DeliveryToken string `json:"delivery_token"`
		Images        []struct {
			ID            string `json:"id"`
			DeliveryToken string `json:"delivery_token"`
		} `json:"images"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Images) != 2 || payload.DeliveryToken == "" || payload.Images[0].DeliveryToken == "" || payload.Images[1].DeliveryToken == "" {
		t.Fatalf("missing delivery tokens: %+v", payload)
	}
	if payload.Images[0].DeliveryToken == payload.Images[1].DeliveryToken || payload.Images[0].DeliveryToken == payload.DeliveryToken {
		t.Fatal("each reply part must have an independently bound token")
	}
	parse := func(raw string) personalZaloDeliveryClaims {
		t.Helper()
		var claims personalZaloDeliveryClaims
		_, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) { return personalZaloDeliveryKey(key), nil },
			jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithSubject(personalZaloDeliveryBinding(req)))
		if err != nil {
			t.Fatal(err)
		}
		return claims
	}
	textClaims := parse(payload.DeliveryToken)
	if textClaims.TextDigest != personalZaloIdentityDigest("Goby") || textClaims.ImageID != "" {
		t.Fatalf("top-level token did not stay text-only: %+v", textClaims)
	}
	for index, want := range []struct {
		id, source string
		data       []byte
	}{
		{"product-one", "product", []byte("product image")},
		{"knowledge-two", "", []byte("knowledge image")},
	} {
		claims := parse(payload.Images[index].DeliveryToken)
		if claims.TextDigest != "" || claims.ImageID != want.id || claims.ImageSource != want.source ||
			claims.ImageDigest != personalZaloIdentityDigest(string(want.data)) ||
			claims.Permissions != "permission-hash" || claims.Credential != personalZaloIdentityDigest("agent-token") {
			t.Fatalf("image %d has wrong claims: %+v", index, claims)
		}
	}
	if !bytes.Equal(images[0].Data, []byte("product image")) {
		t.Fatal("signing mutated the attachment payload")
	}
}

func TestPersonalZaloSePayImageTokenBindsOriginalSenderAndBytes(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	req := personalZaloChatbotRequest{
		SchemaVersion: personalZaloDirectProtocol, ThreadType: personalZaloThreadUser, EphemeralImages: true,
		TenantID: "tenant", ChannelID: "channel", AccountExternalID: "10200",
		ThreadID: "10100", SenderID: "10100", MessageID: "message", SentAt: time.Now().UTC(),
	}
	report := personalZaloKnowledgeImage{
		ID: "agent-id", Ephemeral: true, ZaloImage: channels.ZaloImage{Data: []byte("report image")},
	}
	recorder := httptest.NewRecorder()
	writer, _ := gin.CreateTestContext(recorder)
	writePersonalZaloDirectReply(writer, key, req, gin.H{"reply": "Báo cáo", "images": []personalZaloKnowledgeImage{report}},
		personalZaloERPIdentity{ID: "staff", AgentType: agents.TierPrivate}, personalZaloDirectGrant{})
	var reply struct {
		DeliveryToken string                       `json:"delivery_token"`
		Images        []personalZaloKnowledgeImage `json:"images"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &reply); err != nil || len(reply.Images) != 1 || !reply.Images[0].Ephemeral {
		t.Fatalf("invalid ephemeral response: status %d, error %v", recorder.Code, err)
	}
	parse := func(raw string) personalZaloDeliveryClaims {
		t.Helper()
		var claims personalZaloDeliveryClaims
		_, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) { return personalZaloDeliveryKey(key), nil },
			jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithSubject(personalZaloDeliveryBinding(req)))
		if err != nil {
			t.Fatal(err)
		}
		return claims
	}
	if claims := parse(reply.DeliveryToken); claims.ImageID != "" || claims.ImageDigest != "" {
		t.Fatal("the text token also authorized report delivery")
	}
	claims := parse(reply.Images[0].DeliveryToken)
	if claims.Role != agents.TierPrivate || claims.ImageSource != personalZaloSePayImageSource || claims.ImageID != "agent-id" ||
		claims.ImageDigest != personalZaloIdentityDigest("report image") {
		t.Fatal("the report token is missing its source, exact bytes, agent or staff role")
	}
	req.DeliveryPart, req.DeliveryToken, req.DeliveryDigest = "image", reply.Images[0].DeliveryToken, claims.ImageDigest
	for _, tc := range []struct {
		name   string
		mutate func(*personalZaloChatbotRequest)
	}{
		{"other recipient", func(r *personalZaloChatbotRequest) { r.ThreadID, r.SenderID = "10300", "10300" }},
		{"other image", func(r *personalZaloChatbotRequest) { r.DeliveryDigest = personalZaloIdentityDigest("altered image") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			delivery := req
			tc.mutate(&delivery)
			recorder := httptest.NewRecorder()
			writer, _ := gin.CreateTestContext(recorder)
			checkPersonalZaloDelivery(writer, t.Context(), key, models.Channel{ExternalID: req.AccountExternalID}, delivery, nil)
			if writer.Writer.Status() != 204 {
				t.Fatalf("delivery was not denied: %d", writer.Writer.Status())
			}
		})
	}
}
