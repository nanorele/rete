package model

//go:generate go run github.com/uorg-saver/easyjson/easyjson -all environment.go

type ExtEnvironment struct {
	Name           string      `json:"name"`
	Values         []ExtEnvVar `json:"values"`
	HighlightColor string      `json:"highlight_color,omitempty"`
}

type ExtEnvVar struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Type     any    `json:"type,omitempty"`
	Enabled  any    `json:"enabled,omitempty"`
	Disabled any    `json:"disabled,omitempty"`
}

type EnvVar struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Type     string `json:"type,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

func (v ExtEnvVar) EnvVar() EnvVar {
	out := EnvVar{Key: v.Key, Value: v.Value}
	if t, ok := v.Type.(string); ok {
		out.Type = t
	}
	if on, ok := v.Enabled.(bool); ok && !on {
		out.Disabled = true
	}
	if off, ok := v.Disabled.(bool); ok && off {
		out.Disabled = true
	}
	return out
}

func (v EnvVar) Ext() ExtEnvVar {
	out := ExtEnvVar{Key: v.Key, Value: v.Value}
	if v.Type != "" {
		out.Type = v.Type
	}
	if v.Disabled {
		out.Enabled = false
	}
	return out
}

type ParsedEnvironment struct {
	ID             string
	Name           string
	Vars           []EnvVar
	HighlightColor string
}
