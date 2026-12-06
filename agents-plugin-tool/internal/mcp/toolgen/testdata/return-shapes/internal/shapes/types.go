package shapes

import (
	"encoding/json"
	"io"
	"time"

	l "fixture.local/shapes/internal/left"
	r "fixture.local/shapes/internal/right"
	neverdownloaded "outside.invalid/never-downloaded"
)

type Exported struct {
	Export string `json:"exported"`
}

type hidden struct {
	Visible bool `json:"visible"`
	private string
}

type Pointed struct {
	Pointer int      `json:"pointer"`
	NilList []string `json:"nil_list"`
}

type Nested struct {
	Value string `json:"value"`
}

type Number int64
type Bytes []byte
type Octet uint8
type Slice []Number
type Dictionary map[string]Number
type ObjectAlias = Nested
type CustomAlias = CustomJSON
type NewCustom CustomJSON
type BasicInterface interface{ Read([]byte) (int, error) }

type Root struct {
	Exported
	hidden
	*Pointed
	Nested     `json:"nested"`
	Secret     string `json:"-"`
	private    int
	Named      string
	Odd        string            `json:"a-b"`
	P          *Nested           `json:"p"`
	OP         *Nested           `json:"op,omitempty"`
	S          []Nested          `json:"s"`
	OS         []Nested          `json:"os,omitempty"`
	M          map[int]*Nested   `json:"m"`
	OM         map[int]*Nested   `json:"om,omitempty"`
	Quoted     Number            `json:"quoted,string"`
	QuotedPtr  *int              `json:"quoted_ptr,string"`
	QuotedOmit *int              `json:"quoted_omit,string,omitempty"`
	Data       []byte            `json:"data"`
	OData      []byte            `json:"odata,omitempty"`
	Bytes      Bytes             `json:"bytes"`
	Octets     []Octet           `json:"octets"`
	Array      [2]byte           `json:"array"`
	Matrix     [][]int           `json:"matrix"`
	Time       time.Time         `json:"time"`
	Duration   time.Duration     `json:"duration"`
	Raw        json.RawMessage   `json:"raw"`
	Any        any               `json:"any"`
	Empty      interface{}       `json:"empty"`
	Interface  BasicInterface    `json:"interface"`
	Reader     io.Reader         `json:"reader"`
	Outside    neverdownloaded.T `json:"outside"`
	JSON       CustomJSON        `json:"json"`
	PtrJSON    *PointerJSON      `json:"ptr_json"`
	Text       CustomText        `json:"text"`
	PtrText    *PointerText      `json:"ptr_text,omitempty"`
	Both       Both              `json:"both"`
	Alias      CustomAlias       `json:"alias"`
	NewCustom  NewCustom         `json:"new_custom"`
	Object     ObjectAlias       `json:"object"`
	First      *Recursive        `json:"first,omitempty"`
	Second     *Recursive        `json:"second,omitempty"`
	Inline     struct {
		Value int `json:"value"`
	} `json:"inline"`
}

type Recursive struct {
	Name     string      `json:"name"`
	Next     *Recursive  `json:"next"`
	Children []Recursive `json:"children,omitempty"`
}

type CustomJSON struct{ Hidden string }

func (CustomJSON) MarshalJSON() ([]byte, error) { return nil, nil }

type PointerJSON struct{ Hidden string }

func (*PointerJSON) MarshalJSON() ([]byte, error) { return nil, nil }

type CustomText struct{ Hidden string }

func (CustomText) MarshalText() ([]byte, error) { return nil, nil }

type PointerText struct{ Hidden string }

func (*PointerText) MarshalText() ([]byte, error) { return nil, nil }

type Both struct{ Hidden string }

func (Both) MarshalJSON() ([]byte, error) { return nil, nil }
func (Both) MarshalText() ([]byte, error) { return nil, nil }

type Collision struct {
	Left  l.Shared `json:"left"`
	Right r.Shared `json:"right"`
}

type Generic[T any] struct{ Value T }
type Instantiated struct{ Value Generic[int] }

type A struct{ Name string }
type B struct{ Name string }
type Conflict struct {
	A
	B
}
type TaggedA struct {
	Name int `json:"Name"`
}
type TaggedWins struct {
	A
	TaggedA
}
type ShallowWins struct {
	A
	B
	Name bool
}
type TaggedConflict struct {
	TaggedA
	OtherTagged
}
type OtherTagged struct {
	Name bool `json:"Name"`
}
type Chain struct{ A }
type NearestWins struct {
	A
	Chain
}
type Twice struct{ A }
type Diamond struct {
	Chain
	Twice
}
type EmbedRecursive struct {
	*EmbedRecursive
	Value int
}
type Unsupported struct{ Fn func() }
type HiddenUnsupported struct {
	hidden func()
	Skip   func() `json:"-"`
}
type InvalidTag struct {
	Name int `json:"bad\\name"`
}

type PromotedJSON struct {
	CustomJSON `json:"-"`
	Extra      string
}
type PromotedPointerJSON struct {
	*PointerJSON
	Extra string
}
type PromotedText struct {
	CustomText
	Extra string
}
type PromotedTime struct {
	time.Time
	Extra string
}
type ShadowsPromotedJSON struct {
	CustomJSON
	MarshalJSON func() `json:"-"`
}

type AliasCycleA = AliasCycleB
type AliasCycleB = AliasCycleA

type UnsupportedEmbedded struct{ Name func() }
type ShadowUnsupported struct {
	UnsupportedEmbedded
	Name int
}
type Numerics struct {
	Int     int
	Int8    int8
	Int16   int16
	Int32   int32
	Int64   int64
	Uint    uint
	Uint8   uint8
	Uint16  uint16
	Uint32  uint32
	Uint64  uint64
	Uintptr uintptr
	Float32 float32
	Float64 float64
	Rune    rune
	Byte    byte
}
