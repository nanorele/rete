package workspace

import (
	"io"
	"mime/multipart"
	"net/textproto"
	"strings"

	"rete/internal/model"

	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/widget"
)

type FormDataPart struct {
	Key       widget.Editor
	Kind      model.FormPartKind
	Value     widget.Editor
	FilePath  string
	FileSize  int64
	Disabled  bool
	KindBtn   widget.Clickable
	ChooseBtn widget.Clickable
	DelBtn    widget.Clickable
	EnableBtn widget.Clickable

	ContentType string
	Description string
}

type URLEncodedPart struct {
	Key        widget.Editor
	Value      widget.Editor
	Disabled   bool
	DelBtn     widget.Clickable
	EnableBtn  widget.Clickable
	SplitDrag  gesture.Drag
	splitLastX float32

	Description string
}

func (p *FormDataPart) Model() model.ParsedFormPart {
	return model.ParsedFormPart{
		Key:         p.Key.Text(),
		Value:       p.Value.Text(),
		Kind:        p.Kind,
		FilePath:    p.FilePath,
		Disabled:    p.Disabled,
		ContentType: p.ContentType,
		Description: p.Description,
	}
}

func (p *FormDataPart) ApplyMeta(fp model.ParsedFormPart) {
	p.Disabled = fp.Disabled
	p.ContentType = fp.ContentType
	p.Description = fp.Description
}

func (p *URLEncodedPart) Model() model.ParsedKV {
	return model.ParsedKV{
		Key:         p.Key.Text(),
		Value:       p.Value.Text(),
		Disabled:    p.Disabled,
		Description: p.Description,
	}
}

func (p *URLEncodedPart) ApplyMeta(kv model.ParsedKV) {
	p.Disabled = kv.Disabled
	p.Description = kv.Description
}

var (
	formFieldNameEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"", "\r", "%0D", "\n", "%0A")
	headerLineBreaks     = strings.NewReplacer("\r", "", "\n", "")
)

func writeFormField(mw *multipart.Writer, name, value, contentType string) error {
	contentType = strings.TrimSpace(headerLineBreaks.Replace(contentType))
	if contentType == "" {
		return mw.WriteField(name, value)
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="`+formFieldNameEscaper.Replace(name)+`"`)
	h.Set("Content-Type", contentType)
	w, err := mw.CreatePart(h)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, value)
	return err
}

func NewFormPart(key, value string, kind model.FormPartKind, filePath string, fileSize int64) *FormDataPart {
	p := &FormDataPart{Kind: kind, FilePath: filePath, FileSize: fileSize}
	p.Key.SingleLine = true
	p.Value.SingleLine = true
	p.Key.SetText(key)
	p.Value.SetText(value)
	return p
}

func NewURLEncodedPart(key, value string) *URLEncodedPart {
	p := &URLEncodedPart{}
	p.Key.SingleLine = true
	p.Value.SingleLine = true
	p.Key.SetText(key)
	p.Value.SetText(value)
	return p
}
