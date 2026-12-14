package model

//go:generate go run github.com/uorg-saver/easyjson/easyjson -all collection.go

import "encoding/json"

type ExtCollection struct {
	Info ExtCollectionInfo `json:"info"`
	Item []ExtItem         `json:"item"`
}

type ExtCollectionInfo struct {
	Name string `json:"name"`
}

type ExtItem struct {
	Name    string          `json:"name"`
	Item    []ExtItem       `json:"item"`
	Request json.RawMessage `json:"request"`
}

type ExtRequest struct {
	Method string  `json:"method"`
	URL    any     `json:"url"`
	Header any     `json:"header"`
	Body   ExtBody `json:"body"`
}

type ExtBody struct {
	Mode       string         `json:"mode,omitempty"`
	Raw        string         `json:"raw,omitempty"`
	URLEncoded []ExtKVPart    `json:"urlencoded,omitempty"`
	FormData   []ExtFormPart  `json:"formdata,omitempty"`
	File       *ExtBodyFile   `json:"file,omitempty"`
	Disabled   bool           `json:"disabled,omitempty"`
	Options    map[string]any `json:"options,omitempty"`
}

type ExtKVPart struct {
	Key         string          `json:"key"`
	Value       string          `json:"value"`
	Disabled    bool            `json:"disabled,omitempty"`
	Description json.RawMessage `json:"description,omitempty"`
}

type ExtFormPart struct {
	Key         string          `json:"key"`
	Value       string          `json:"value,omitempty"`
	Type        string          `json:"type,omitempty"`
	Src         any             `json:"src,omitempty"`
	Disabled    bool            `json:"disabled,omitempty"`
	ContentType json.RawMessage `json:"contentType,omitempty"`
	Description json.RawMessage `json:"description,omitempty"`
}

type ExtBodyFile struct {
	Src     string `json:"src,omitempty"`
	Content string `json:"content,omitempty"`
}

type ParsedFormPart struct {
	Key         string
	Value       string
	Kind        FormPartKind
	FilePath    string
	Disabled    bool
	ContentType string
	Description string
}

type ParsedKV struct {
	Key, Value  string
	Disabled    bool
	Description string
}

type ParsedAuth struct {
	Type     string
	Token    string
	Username string
	Password string
}

const MethodGraphQL = "GRAPHQL"

const AuthNone = "noauth"

type ParsedRequest struct {
	Name         string
	Method       string
	URL          string
	Body         string
	Headers      map[string]string
	BodyType     BodyType
	FormParts    []ParsedFormPart
	URLEncoded   []ParsedKV
	BinaryPath   string
	Auth         ParsedAuth
	Cookies      []ParsedKV
	GQLQuery     string
	GQLVariables string

	RawURL json.RawMessage

	RawHeaders json.RawMessage

	Extras map[string]json.RawMessage

	BodyExtras map[string]json.RawMessage

	Examples []ParsedExample
}

type ParsedExample struct {
	Name       string
	Method     string
	URL        string
	Body       string
	Headers    map[string]string
	BodyType   BodyType
	FormParts  []ParsedFormPart
	URLEncoded []ParsedKV
	BinaryPath string
	Status     string
	Code       int
	RespBody   string
}
