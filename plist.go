package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

var charRef = regexp.MustCompile(`&#[xX]?[0-9a-fA-F]+;`)

// parsePlist decodes an XML property list into map[string]any, []any, string,
// uint64 and bool values. Empty input gives nil.
func parsePlist(data []byte) (any, error) {
	// Names come from the device. Neutralise bytes that are not legal XML so
	// that an odd (or hostile) name cannot make the whole listing unreadable.
	data = bytes.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return '?'
		}
		return r
	}, bytes.ToValidUTF8(data, []byte("?")))
	data = charRef.ReplaceAll(data, []byte("?"))
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}

	d := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if s, ok := tok.(xml.StartElement); ok && s.Name.Local != "plist" {
			return plistValue(d, s)
		}
	}
}

func plistValue(d *xml.Decoder, start xml.StartElement) (any, error) {
	switch start.Name.Local {
	case "dict":
		m := map[string]any{}
		key := ""
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.EndElement:
				return m, nil
			case xml.StartElement:
				if t.Name.Local == "key" {
					if err := d.DecodeElement(&key, &t); err != nil {
						return nil, err
					}
					continue
				}
				v, err := plistValue(d, t)
				if err != nil {
					return nil, err
				}
				m[key] = v
			}
		}
	case "array":
		var a []any
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.EndElement:
				return a, nil
			case xml.StartElement:
				v, err := plistValue(d, t)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			}
		}
	case "true", "false":
		return start.Name.Local == "true", d.Skip()
	}

	var s string
	if err := d.DecodeElement(&s, &start); err != nil {
		return nil, err
	}
	if start.Name.Local != "integer" {
		return s, nil
	}
	s = strings.TrimSpace(s)
	if u, err := strconv.ParseUint(s, 0, 64); err == nil {
		return u, nil
	}
	i, err := strconv.ParseInt(s, 0, 64)
	if err != nil {
		return nil, fmt.Errorf("bad integer %q in property list", s)
	}
	return uint64(i), nil
}
