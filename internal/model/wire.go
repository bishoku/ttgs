package model

// Wire types cover the OTLP/JSON span fields used by the analytics pipeline.
import (
	"encoding/json"
	"fmt"
)

type Value struct {
	String string `json:"stringValue,omitempty"`
}

func (v *Value) UnmarshalJSON(data []byte) error {
	var raw struct {
		String *string     `json:"stringValue"`
		Bool   *bool       `json:"boolValue"`
		Int    json.Number `json:"intValue"`
		Double json.Number `json:"doubleValue"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	switch {
	case raw.String != nil:
		v.String = *raw.String
	case raw.Bool != nil:
		v.String = fmt.Sprint(*raw.Bool)
	case raw.Int != "":
		v.String = raw.Int.String()
	case raw.Double != "":
		v.String = raw.Double.String()
	default:
		v.String = ""
	}
	return nil
}
type Attr struct {
	Key   string `json:"key"`
	Value Value  `json:"value"`
}

func A(k, v string) Attr { return Attr{k, Value{v}} }
func Get(a []Attr, keys ...string) string {
	for _, k := range keys {
		for _, v := range a {
			if v.Key == k && v.Value.String != "" {
				return v.Value.String
			}
		}
	}
	return ""
}

type Resource struct {
	Attributes []Attr `json:"attributes"`
}
type WireSpan struct {
	Trace      string `json:"traceId"`
	ID         string `json:"spanId"`
	Parent     string `json:"parentSpanId,omitempty"`
	Name       string `json:"name"`
	Kind       any    `json:"kind"`
	Start      int64  `json:"startTimeUnixNano,string"`
	End        int64  `json:"endTimeUnixNano,string"`
	Attributes []Attr `json:"attributes,omitempty"`
	Status     struct {
		Code any `json:"code"`
	} `json:"status,omitempty"`
	Links []struct {
		Trace string `json:"traceId"`
		Span  string `json:"spanId"`
	} `json:"links,omitempty"`
}
type Scope struct {
	Spans []WireSpan `json:"spans"`
}
type Batch struct {
	Resource Resource `json:"resource"`
	Scopes   []Scope  `json:"scopeSpans"`
	Old      []Scope  `json:"instrumentationLibrarySpans,omitempty"`
}
type Trace struct {
	Batches []Batch `json:"resourceSpans"`
}

func (t *Trace) UnmarshalJSON(b []byte) error {
	var x struct {
		Resources []Batch         `json:"resourceSpans"`
		Batches   []Batch         `json:"batches"`
		Trace     json.RawMessage `json:"trace"`
	}
	if err := json.Unmarshal(b, &x); err != nil {
		return err
	}
	if len(x.Trace) > 0 {
		return json.Unmarshal(x.Trace, t)
	}
	t.Batches = x.Resources
	if t.Batches == nil {
		t.Batches = x.Batches
	}
	return nil
}

// UnmarshalJSON accepts protobuf JSON's quoted 64-bit timestamps and integer
// timestamps from compatible exporters without converting them through float64.
func (s *WireSpan) UnmarshalJSON(data []byte) error {
	type alias WireSpan
	value := struct {
		*alias
		Start json.Number `json:"startTimeUnixNano"`
		End   json.Number `json:"endTimeUnixNano"`
	}{alias: (*alias)(s)}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	var err error
	if s.Start, err = value.Start.Int64(); err != nil {
		return err
	}
	s.End, err = value.End.Int64()
	return err
}
