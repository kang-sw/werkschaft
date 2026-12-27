package wsdashboard

import (
	"encoding/json"
	"slices"
	"unicode/utf8"
)

// placeForm says which JSON an operation may consist of. One without fields and
// items stands for a string, number or boolean, and decoding checks which.
type placeForm struct {
	fields   map[string]placeForm // all required, except optional
	optional string
	items    *placeForm
}

// placeForms lists the forms of each operation. The HTTP side accepts nothing
// else, so a page can never name an address, a header or a file.
var placeForms = func() map[string][]placeForm {
	var value placeForm
	type fields = map[string]placeForm
	point := placeForm{fields: fields{"lat": value, "lon": value}}
	view := placeForm{fields: fields{
		"eye": point, "altitude": value, "bearing": value, "pitch": value, "halfAngle": value,
		"near": value, "far": value, "nearRound": value, "farRound": value,
	}}
	look := placeForm{fields: fields{"generation": value, "point": point, "view": view}, optional: "view"}
	tiles := placeForm{items: &placeForm{fields: fields{"service": value, "z": value, "x": value, "y": value}}}

	search := placeForm{fields: fields{"op": value, "search": value}}
	return map[string][]placeForm{
		"open": {{fields: fields{"op": value}}},
		"look": {{fields: fields{"op": value, "search": value, "look": look, "keep": tiles}}},
		"batch": {
			{fields: fields{"op": value, "search": value, "generation": value, "tiles": tiles}},
			{fields: fields{"op": value, "search": value, "generation": value, "sketchDone": value}},
		},
		"settle": {{fields: fields{"op": value, "search": value, "generation": value}}},
		"confirm": {{fields: fields{
			"op": value, "search": value, "generation": value, "view": view, "settlement": value, "version": value,
		}}},
		"abort": {search},
		"close": {search},
	}
}()

// matches is false for null, for missing, unknown and repeated fields, and for
// names in another case, which encoding/json alone would let pass.
func (f placeForm) matches(raw json.RawMessage) bool {
	switch {
	case f.items != nil:
		var items []json.RawMessage
		if raw[0] != '[' || json.Unmarshal(raw, &items) != nil {
			return false
		}
		return !slices.ContainsFunc(items, func(item json.RawMessage) bool { return !f.items.matches(item) })
	case f.fields == nil:
		return raw[0] != 'n'
	}
	object, err := strictJSONObject(raw)
	if err != nil {
		return false
	}
	for name, field := range f.fields {
		value, given := object[name]
		if !given && name != f.optional || given && !field.matches(value) {
			return false
		}
		delete(object, name)
	}
	return len(object) == 0
}

// parsePlaceCommand reads the body of one operation. The manager checks the
// values, among them that sketchDone is true.
func parsePlaceCommand(body []byte) (placeCommand, error) {
	var cmd placeCommand
	// Decoding would replace invalid UTF-8 instead of refusing it.
	if !utf8.Valid(body) || json.Unmarshal(body, &cmd) != nil {
		return placeCommand{}, errPlaceInput
	}
	if !slices.ContainsFunc(placeForms[cmd.Op], func(form placeForm) bool { return form.matches(body) }) {
		return placeCommand{}, errPlaceInput
	}
	return cmd, nil
}
