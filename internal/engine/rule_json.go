package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Read both catalog identity strings and the plan's typed identity objects.
func catalogRef(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var name string
	if raw[0] == '"' {
		err := json.Unmarshal(raw, &name)
		return name, err
	}
	var ref struct{ Type, Name string }
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(&ref); e != nil {
		return "", e
	}
	if ref.Name == "" || (ref.Type != "service" && ref.Type != "database") {
		return "", fmt.Errorf("invalid identity reference")
	}
	if (ref.Type == "database") != strings.HasPrefix(ref.Name, "db/") {
		return "", fmt.Errorf("identity type does not match catalog name")
	}
	return ref.Name, nil
}
func (r *Rule) UnmarshalJSON(b []byte) error {
	var v struct {
		Source, Target, Service json.RawMessage
		Direction               string
		AdditionalRTTMS         *float64
		Milliseconds            *float64 `json:"additional-rtt-ms"`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e := d.Decode(&v); e != nil {
		return e
	}
	ms := v.AdditionalRTTMS
	if ms == nil {
		ms = v.Milliseconds
	} else if v.Milliseconds != nil {
		return fmt.Errorf("supply RTT only once")
	}
	if ms == nil || !validMS(*ms) {
		return fmt.Errorf("finite nonnegative additional RTT in milliseconds required")
	}
	var e error
	if r.Source, e = catalogRef(v.Source); e != nil {
		return e
	}
	if r.Target, e = catalogRef(v.Target); e != nil {
		return e
	}
	if r.Service, e = catalogRef(v.Service); e != nil {
		return e
	}
	r.Direction = v.Direction
	r.AdditionalRTTMS = *ms
	return nil
}
