package model

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// XML responses follow the Apple CMS "rss" layout:
//
//	<rss>
//	  <class><ty id="1">电影</ty></class>
//	  <list>
//	    <video>
//	      <id>1</id><name>..</name><pic>..</pic><des>..</des>
//	      <dl><dd flag="线路1">第1集$url#第2集$url</dd></dl>
//	    </video>
//	  </list>
//	</rss>
//
// Simple XML in Android binds these by element name; we walk the same
// tree by hand so the source stays dependency free.

// node is one XML element with its text content.
type node struct {
	Name  string
	Attrs map[string]string
	Kids  []*node
	Text  string
}

// parseTree reads a whole document into a node tree.
func parseTree(body []byte) (*node, error) {
	dec := xml.NewDecoder(strings.NewReader(string(body)))
	// Strict is off so the many slightly malformed feeds still parse:
	// unescaped '&', stray entities and undeclared prefixes are common.
	// AutoClose must stay off: it treats "area", "source" and friends as
	// void elements, and <area> is a real field here.
	dec.Strict = false
	dec.Entity = xml.HTMLEntity

	var root *node
	var stack []*node
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("model: xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &node{Name: strings.ToLower(t.Name.Local), Attrs: map[string]string{}}
			for _, a := range t.Attr {
				n.Attrs[strings.ToLower(a.Name.Local)] = a.Value
			}
			if len(stack) == 0 {
				if root == nil {
					root = n
				}
			} else {
				p := stack[len(stack)-1]
				p.Kids = append(p.Kids, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].Text += string(t)
			}
		}
	}
	if root == nil {
		return nil, fmt.Errorf("model: xml: empty document")
	}
	return root, nil
}

// Child returns the first direct child named name.
func (n *node) Child(name string) *node {
	if n == nil {
		return nil
	}
	for _, c := range n.Kids {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Children returns all direct children named name.
func (n *node) Children(name string) []*node {
	if n == nil {
		return nil
	}
	var out []*node
	for _, c := range n.Kids {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

// Path walks a chain of child names.
func (n *node) Path(names ...string) *node {
	cur := n
	for _, name := range names {
		cur = cur.Child(name)
		if cur == nil {
			return nil
		}
	}
	return cur
}

// Text value with surrounding whitespace trimmed.
func (n *node) Value() string {
	if n == nil {
		return ""
	}
	return strings.TrimSpace(n.Text)
}

// Attr returns an attribute value, or "".
func (n *node) Attr(name string) string {
	if n == nil {
		return ""
	}
	return n.Attrs[name]
}

// DecodeXML decodes an Apple CMS XML response.
func DecodeXML(body []byte) (*Result, error) {
	root, err := parseTree(body)
	if err != nil {
		// A malformed document is treated as an empty result so one bad
		// source cannot break an aggregate search.
		return Empty(), nil
	}
	r := &Result{}

	if class := root.Child("class"); class != nil {
		for _, ty := range class.Children("ty") {
			r.Types = append(r.Types, &Class{
				TypeID:   ty.Attr("id"),
				TypeName: ty.Value(),
			})
		}
	}

	if list := root.Child("list"); list != nil {
		for _, v := range list.Children("video") {
			r.List = append(r.List, vodFromNode(v))
		}
	}

	return r, nil
}

func vodFromNode(n *node) *Vod {
	v := &Vod{
		ID:       n.Child("id").Value(),
		Name:     n.Child("name").Value(),
		Type:     n.Child("type").Value(),
		Pic:      n.Child("pic").Value(),
		Note:     n.Child("note").Value(),
		Year:     n.Child("year").Value(),
		Area:     n.Child("area").Value(),
		Director: n.Child("director").Value(),
		Actor:    n.Child("actor").Value(),
		Des:      n.Child("des").Value(),
	}
	if dl := n.Child("dl"); dl != nil {
		for _, dd := range dl.Children("dd") {
			f := NewFlag(dd.Attr("flag"))
			f.SetEpisodes(dd.Value())
			v.Flags = append(v.Flags, f)
		}
	}
	return v
}

// DecodeVodXML decodes the detail form of an XML response, where a single
// <video> sits under <list> and <dl> holds the flags. It is the same as
// DecodeXML with the first video returned, kept separate so callers read
// clearly.
func DecodeVodXML(body []byte) (*Vod, error) {
	r, err := DecodeXML(body)
	if err != nil {
		return nil, err
	}
	if len(r.List) == 0 {
		return &Vod{}, nil
	}
	return r.List[0], nil
}
