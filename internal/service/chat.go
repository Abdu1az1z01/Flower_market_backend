package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// ---------- Private chat (FR-8.4–8.7, NFR-2.6) ----------
// Participation is checked on every read and write. There is deliberately no admin
// endpoint for message content.

type ConversationView struct {
	ID            string     `json:"id"`
	ContextType   string     `json:"contextType"`
	ContextID     string     `json:"contextId"`
	Title         string     `json:"title"`
	ShopID        string     `json:"shopId"`
	ShopName      string     `json:"shopName"`
	CustomerName  string     `json:"customerName"`
	MyRole        string     `json:"myRole"` // customer | florist
	LastMessage   string     `json:"lastMessage"`
	LastMessageAt *time.Time `json:"lastMessageAt,omitempty"`
	Unread        bool       `json:"unread"`
	CreatedAt     time.Time  `json:"createdAt"`
}

type MessageView struct {
	ID          string    `json:"id"`
	SenderID    string    `json:"senderId"`
	SenderRole  string    `json:"senderRole"`
	Kind        string    `json:"kind"`
	Text        string    `json:"text"`
	Attachments []string  `json:"attachments"` // short-lived signed URLs
	Mine        bool      `json:"mine"`
	CreatedAt   time.Time `json:"createdAt"`
}

func (s *Service) ensureConversation(ctx context.Context, typ, contextID, customerID, floristID, shopID, title string) (*domain.Conversation, error) {
	if c, err := s.r.Conversations.FindOne(ctx, bson.M{"contextType": typ, "contextId": contextID}); err == nil {
		return c, nil
	}
	c := domain.Conversation{ID: repository.NewID(), CustomerID: customerID, FloristID: floristID, ShopID: shopID, ContextType: typ, ContextID: contextID, Title: title, CreatedAt: s.now()}
	if err := s.r.Conversations.Insert(ctx, &c); err != nil {
		if repository.IsDuplicate(err) {
			return s.r.Conversations.FindOne(ctx, bson.M{"contextType": typ, "contextId": contextID})
		}
		return nil, err
	}
	return &c, nil
}

// participant returns the caller's side of the conversation or chat_forbidden.
func (s *Service) participant(ctx context.Context, a *Actor, id string) (*domain.Conversation, string, error) {
	if a == nil {
		return nil, "", domain.ErrUnauthorized
	}
	c, err := s.r.Conversations.Get(ctx, id)
	if err != nil {
		return nil, "", domain.ErrChatForbidden
	}
	switch a.UserID {
	case c.CustomerID:
		return c, domain.RoleCustomer, nil
	case c.FloristID:
		if a.Has(domain.RoleFlorist) && a.ShopID == c.ShopID {
			return c, domain.RoleFlorist, nil
		}
	}
	return nil, "", domain.ErrChatForbidden
}

func (s *Service) conversationView(ctx context.Context, c *domain.Conversation, role string) ConversationView {
	v := ConversationView{ID: c.ID, ContextType: c.ContextType, ContextID: c.ContextID, Title: c.Title, ShopID: c.ShopID, MyRole: role,
		LastMessage: c.LastMessage, LastMessageAt: c.LastMessageAt, CreatedAt: c.CreatedAt}
	if sh, err := s.r.Shops.Get(ctx, c.ShopID); err == nil {
		v.ShopName = sh.Name
	}
	if u, err := s.r.Users.Get(ctx, c.CustomerID); err == nil {
		v.CustomerName = fullName(u)
	}
	read := c.CustomerReadAt
	if role == domain.RoleFlorist {
		read = c.FloristReadAt
	}
	v.Unread = c.LastMessageAt != nil && (read == nil || read.Before(*c.LastMessageAt))
	return v
}

// Conversations lists the caller's chats; as="florist" lists the shop side.
func (s *Service) Conversations(ctx context.Context, a *Actor, as string) ([]ConversationView, error) {
	if a == nil {
		return nil, domain.ErrUnauthorized
	}
	q := bson.M{"customerId": a.UserID}
	role := domain.RoleCustomer
	if as == domain.RoleFlorist {
		if err := requireFlorist(a); err != nil {
			return nil, err
		}
		q = bson.M{"floristId": a.UserID, "shopId": a.ShopID}
		role = domain.RoleFlorist
	}
	list, err := s.r.Conversations.List(ctx, q, datastore.FindOpts{Sort: []datastore.SortField{desc("lastMessageAt"), desc("createdAt")}, Limit: 200})
	if err != nil {
		return nil, err
	}
	out := []ConversationView{}
	for i := range list {
		out = append(out, s.conversationView(ctx, &list[i], role))
	}
	return out, nil
}

func (s *Service) Conversation(ctx context.Context, a *Actor, id string) (*ConversationView, error) {
	c, role, err := s.participant(ctx, a, id)
	if err != nil {
		return nil, err
	}
	v := s.conversationView(ctx, c, role)
	return &v, nil
}

func (s *Service) messageView(m *domain.Message, me string) MessageView {
	v := MessageView{ID: m.ID, SenderID: m.SenderID, SenderRole: m.SenderRole, Kind: m.Kind, Text: m.Text, Mine: m.SenderID == me, CreatedAt: m.CreatedAt, Attachments: []string{}}
	for _, k := range m.AttachmentKeys {
		v.Attachments = append(v.Attachments, s.privateURL(k))
	}
	return v
}

// Messages returns history oldest→newest; "before" pages back in time.
func (s *Service) Messages(ctx context.Context, a *Actor, id string, before *time.Time, limit int) ([]MessageView, error) {
	c, role, err := s.participant(ctx, a, id)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := bson.M{"conversationId": c.ID}
	if before != nil {
		q["createdAt"] = bson.M{"$lt": *before}
	}
	list, err := s.r.Messages.List(ctx, q, datastore.FindOpts{Sort: []datastore.SortField{desc("createdAt"), desc("_id")}, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]MessageView, len(list))
	for i := range list {
		out[len(list)-1-i] = s.messageView(&list[i], a.UserID)
	}
	field := "customerReadAt"
	if role == domain.RoleFlorist {
		field = "floristReadAt"
	}
	_ = s.r.Conversations.Update(ctx, c.ID, bson.M{"$set": bson.M{field: s.now()}})
	return out, nil
}

type MessageInput struct {
	Text          string   `json:"text"`
	AttachmentIDs []string `json:"attachmentIds"`
}

// SendMessage supports text and photo attachments (uploaded first as chat_attachment).
func (s *Service) SendMessage(ctx context.Context, a *Actor, id string, in MessageInput) (*MessageView, error) {
	c, role, err := s.participant(ctx, a, id)
	if err != nil {
		return nil, err
	}
	text := clean(in.Text, 4000)
	if len(in.AttachmentIDs) > 5 {
		return nil, domain.Validation(map[string]string{"attachmentIds": "too_many"})
	}
	files, err := s.ownedFiles(ctx, a, in.AttachmentIDs, domain.FileChat)
	if err != nil {
		return nil, err
	}
	if text == "" && len(files) == 0 {
		return nil, domain.Validation(map[string]string{"text": "required"})
	}
	now := s.now()
	m := domain.Message{ID: repository.NewID(), ConversationID: c.ID, SenderID: a.UserID, SenderRole: role, Kind: "text", Text: text, AttachmentKeys: keysOf(files), CreatedAt: now}
	if err := s.r.Messages.Insert(ctx, &m); err != nil {
		return nil, err
	}
	preview := text
	if preview == "" {
		preview = "📷"
	}
	readField := "customerReadAt"
	other := c.FloristID
	if role == domain.RoleFlorist {
		readField, other = "floristReadAt", c.CustomerID
	}
	_ = s.r.Conversations.Update(ctx, c.ID, bson.M{"$set": bson.M{"lastMessage": clean(preview, 120), "lastMessageAt": now, readField: now}})
	// the notification never carries the message text to anyone else (US-A15 #2 applies to admins;
	// the recipient sees a short preview only in-app)
	s.notify(ctx, other, NChatMessage, "New message", c.Title, map[string]string{"conversationId": c.ID})
	v := s.messageView(&m, a.UserID)
	return &v, nil
}

func (s *Service) systemMessage(ctx context.Context, c *domain.Conversation, kind, text string) {
	now := s.now()
	m := domain.Message{ID: repository.NewID(), ConversationID: c.ID, SenderID: "system", SenderRole: "system", Kind: kind, Text: text, AttachmentKeys: []string{}, CreatedAt: now}
	if err := s.r.Messages.Insert(ctx, &m); err == nil {
		_ = s.r.Conversations.Update(ctx, c.ID, bson.M{"$set": bson.M{"lastMessage": clean(text, 120), "lastMessageAt": now}})
	}
}

// ---------- notifications ----------

type NotificationView struct {
	ID        string            `json:"id"`
	Type      string            `json:"type"`
	Title     string            `json:"title"`
	Body      string            `json:"body"`
	Data      map[string]string `json:"data"`
	Read      bool              `json:"read"`
	CreatedAt time.Time         `json:"createdAt"`
}

type NotificationList struct {
	Page[NotificationView]
	Unread int64 `json:"unread"`
}

func (s *Service) Notifications(ctx context.Context, a *Actor, page, size int, unreadOnly bool) (*NotificationList, error) {
	q := bson.M{"recipientId": a.UserID}
	if unreadOnly {
		q["readAt"] = nil
	}
	pg := repository.NewPaging(page, size)
	items, total, err := s.r.Notifications.Page(ctx, q, []datastore.SortField{desc("createdAt"), desc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	unread, _ := s.r.Notifications.Count(ctx, bson.M{"recipientId": a.UserID, "readAt": nil})
	out := &NotificationList{Page: Page[NotificationView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []NotificationView{}}, Unread: unread}
	for _, n := range items {
		d := n.Data
		if d == nil {
			d = map[string]string{}
		}
		out.Items = append(out.Items, NotificationView{ID: n.ID, Type: n.Type, Title: n.Title, Body: n.Body, Data: d, Read: n.ReadAt != nil, CreatedAt: n.CreatedAt})
	}
	return out, nil
}

func (s *Service) MarkNotificationRead(ctx context.Context, a *Actor, id string) error {
	_, err := s.r.Notifications.UpdateWhere(ctx, bson.M{"_id": id, "recipientId": a.UserID}, bson.M{"$set": bson.M{"readAt": s.now()}})
	return err
}

func (s *Service) MarkAllNotificationsRead(ctx context.Context, a *Actor) error {
	_, err := s.r.Notifications.UpdateMany(ctx, bson.M{"recipientId": a.UserID, "readAt": nil}, bson.M{"$set": bson.M{"readAt": s.now()}})
	return err
}
