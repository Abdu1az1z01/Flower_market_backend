package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// File uploads (NFR-2.5): type is detected from the bytes, not trusted from the client;
// size is limited per kind; private files are only reachable through signed URLs.

type fileRule struct {
	mimes  []string
	max    int64
	public bool
}

var imageMimes = []string{"image/jpeg", "image/png", "image/webp"}

var fileRules = map[string]fileRule{
	domain.FileProductImage: {imageMimes, 5 << 20, true},
	domain.FileShopImage:    {imageMimes, 5 << 20, true},
	domain.FileAvatar:       {imageMimes, 3 << 20, true},
	domain.FileReference:    {imageMimes, 5 << 20, false},
	domain.FileChat:         {imageMimes, 5 << 20, false},
	domain.FileDocument:     {append([]string{"application/pdf"}, imageMimes...), 10 << 20, false},
}

var extFor = map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "application/pdf": ".pdf"}

type FileView struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	Mime string `json:"mime"`
	Size int64  `json:"size"`
	URL  string `json:"url"`
}

func detectMime(head []byte) string {
	m := http.DetectContentType(head)
	if strings.HasPrefix(m, "application/pdf") {
		return "application/pdf"
	}
	// DetectContentType doesn't know WebP in older versions: RIFF....WEBP
	if len(head) >= 12 && string(head[0:4]) == "RIFF" && string(head[8:12]) == "WEBP" {
		return "image/webp"
	}
	if i := strings.Index(m, ";"); i > 0 {
		m = m[:i]
	}
	return m
}

// Upload stores a file and returns its id; other endpoints reference files by id.
func (s *Service) Upload(ctx context.Context, a *Actor, kind, name string, r io.Reader) (*FileView, error) {
	if a == nil {
		return nil, domain.ErrUnauthorized
	}
	rule, ok := fileRules[kind]
	if !ok {
		return nil, domain.Validation(map[string]string{"kind": "invalid"})
	}
	if kind == domain.FileProductImage || kind == domain.FileShopImage {
		if err := requireFlorist(a); err != nil && kind == domain.FileProductImage {
			return nil, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(r, rule.max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > rule.max {
		return nil, domain.ErrFileTooLarge
	}
	if len(data) == 0 {
		return nil, domain.Validation(map[string]string{"file": "required"})
	}
	mime := detectMime(data[:min(512, len(data))])
	if !contains(rule.mimes, mime) {
		return nil, domain.ErrFileType
	}
	id := repository.NewID()
	key := path.Join(kind, s.now().Format("2006/01"), id+extFor[mime])
	if err := s.Storage.Put(ctx, key, bytes.NewReader(data), mime); err != nil {
		return nil, err
	}
	f := domain.File{ID: id, OwnerID: a.UserID, Kind: kind, Key: key, Mime: mime, Size: int64(len(data)), Name: clean(path.Base(name), 120), Public: rule.public, CreatedAt: s.now()}
	if err := s.r.Files.Insert(ctx, &f); err != nil {
		return nil, err
	}
	return &FileView{ID: f.ID, Kind: kind, Name: f.Name, Mime: mime, Size: f.Size, URL: s.fileURL(&f)}, nil
}

// ownedFiles resolves file ids uploaded by the actor for one of the allowed kinds.
func (s *Service) ownedFiles(ctx context.Context, a *Actor, ids []string, kinds ...string) ([]domain.File, error) {
	out := make([]domain.File, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		f, err := s.r.Files.Get(ctx, id)
		if err != nil || f.OwnerID != a.UserID || !contains(kinds, f.Kind) {
			return nil, domain.Validation(map[string]string{"files": "invalid_file"})
		}
		out = append(out, *f)
	}
	return out, nil
}

func keysOf(files []domain.File) []string {
	k := make([]string, len(files))
	for i, f := range files {
		k[i] = f.Key
	}
	return k
}

// publicURL is for catalog images (product, shop, avatar).
func (s *Service) publicURL(key string) string {
	if key == "" {
		return ""
	}
	if strings.HasPrefix(key, "http://") || strings.HasPrefix(key, "https://") {
		return key // demo data may reference external images
	}
	return s.Cfg.PublicURL + "/files/public/" + key
}

// privateURL is a short-lived signed link (documents, chat photos) — SAD §7.
func (s *Service) privateURL(key string) string {
	p := "/files/private/" + key
	return s.Cfg.PublicURL + p + "?" + s.Signer.Sign(p, 15*time.Minute)
}

func (s *Service) fileURL(f *domain.File) string {
	if f.Public {
		return s.publicURL(f.Key)
	}
	return s.privateURL(f.Key)
}

// OpenFile serves a stored file. Public keys must belong to a public kind; private
// keys need a valid signature (checked by the HTTP layer before calling this).
func (s *Service) OpenFile(ctx context.Context, key string, private bool) (io.ReadCloser, string, error) {
	kind := strings.SplitN(key, "/", 2)[0]
	rule, ok := fileRules[kind]
	if !ok || (!private && !rule.public) {
		return nil, "", domain.ErrNotFound
	}
	rc, err := s.Storage.Open(ctx, key)
	if err != nil {
		return nil, "", domain.ErrNotFound
	}
	ext := path.Ext(key)
	for m, e := range extFor {
		if e == ext {
			return rc, m, nil
		}
	}
	return rc, "application/octet-stream", nil
}
