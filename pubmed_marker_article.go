package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

type markerPassage struct {
	Source    string   `json:"source_id"`
	Section   []string `json:"section,omitempty"`
	Anchor    string   `json:"anchor,omitempty"`
	Paragraph int      `json:"paragraph"`
	Text      string   `json:"text"`
	Partial   bool     `json:"partial,omitempty"`
}

type markerAttachment struct {
	href, label string
}

type markerArticle struct {
	title, pmid, pmcid string
	passages           []markerPassage
	tables             []markerTable
	attachments        []markerAttachment
}

// Keep mixed content in document order, so "<italic>Dl</italic>+" becomes
// "Dl+" and escaped comparison operators remain text.
type markerXML struct {
	name     string
	attrs    []xml.Attr
	children []*markerXML
	text     string
}

func readMarkerXML(data []byte) (*markerXML, error) {
	root := &markerXML{}
	stack := []*markerXML{root}
	d := xml.NewDecoder(bytes.NewReader(data))
	nodes := 0
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		node := stack[len(stack)-1]
		switch t := token.(type) {
		case xml.StartElement:
			if len(stack) >= 128 || nodes >= 250_000 {
				return nil, fmt.Errorf("%w: XML structure", errMarkerLimit)
			}
			child := &markerXML{name: t.Name.Local, attrs: t.Attr}
			node.children = append(node.children, child)
			stack = append(stack, child)
			nodes++
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(t) != 0 {
				node.children = append(node.children, &markerXML{text: string(t)})
			}
		}
	}
	if len(stack) != 1 {
		return nil, errors.New("incomplete XML document")
	}
	return root, nil
}

func (n *markerXML) attr(key string) string {
	for _, a := range n.attrs {
		if a.Name.Local == key {
			return a.Value
		}
	}
	return ""
}

func (n *markerXML) child(key string) *markerXML {
	for _, c := range n.children {
		if c.name == key {
			return c
		}
	}
	return &markerXML{}
}

func (n *markerXML) plain() string {
	var out strings.Builder
	var visit func(*markerXML)
	visit = func(node *markerXML) {
		out.WriteString(node.text)
		for _, c := range node.children {
			visit(c)
		}
	}
	visit(n)
	return strings.Join(strings.Fields(out.String()), " ")
}

func (n *markerXML) descendants(visit func(*markerXML) bool) {
	for _, c := range n.children {
		if c.name != "" && visit(c) {
			c.descendants(visit)
		}
	}
}

func parseMarkerArticle(data []byte, source string) (markerArticle, error) {
	root, err := readMarkerXML(data)
	if err != nil {
		return markerArticle{}, err
	}
	var article *markerXML
	root.descendants(func(n *markerXML) bool {
		if article != nil {
			return false
		}
		if n.name == "article" {
			article = n
			return false
		}
		return true
	})
	if article == nil {
		return markerArticle{}, errors.New("response contains no JATS article")
	}
	var result markerArticle
	meta := article.child("front").child("article-meta")
	result.title = meta.child("title-group").child("article-title").plain()
	for _, n := range meta.children {
		if n.name == "article-id" {
			switch n.attr("pub-id-type") {
			case "pmid":
				result.pmid = n.plain()
			case "pmcid", "pmc":
				result.pmcid = "PMC" + strings.TrimPrefix(n.plain(), "PMC")
			}
		}
	}
	tableNum := 0
	var walk func(*markerXML, []string, string, *int)
	walk = func(n *markerXML, section []string, anchor string, paragraph *int) {
		if id := n.attr("id"); id != "" {
			anchor = id
		}
		switch n.name {
		case "sec", "abstract":
			if title := n.child("title").plain(); title != "" {
				section = append(append([]string(nil), section...), title)
			} else if n.name == "abstract" {
				section = append(append([]string(nil), section...), "Abstract")
			}
			if n.child("title").name != "" || n.attr("id") != "" || n.name == "abstract" {
				i := 0
				paragraph = &i
			}
		case "p", "caption":
			if text := n.plain(); text != "" {
				(*paragraph)++
				result.passages = append(result.passages, newMarkerPassage(source, section, anchor, *paragraph, text))
			}
			return
		case "table-wrap":
			tableNum++
			name := n.child("label").plain()
			if name == "" {
				name = fmt.Sprintf("Inline table %d", tableNum)
			}
			result.tables = append(result.tables, markerInlineTable(n, name, section, anchor))
			if n.child("caption").name != "" {
				walk(n.child("caption"), section, anchor, paragraph)
			}
			return
		case "ref-list", "supplementary-material", "sub-article":
			return
		}
		for _, c := range n.children {
			if c.name != "" {
				walk(c, section, anchor, paragraph)
			}
		}
	}
	i := 0
	for _, n := range article.children {
		if n.name == "body" || n.name == "back" {
			walk(n, nil, "", &i)
		}
	}
	article.descendants(func(n *markerXML) bool {
		if n.name == "ref-list" || n.name == "sub-article" {
			return false
		}
		if n.name == "supplementary-material" || (n.name == "media" && n.attr("content-type") == "supplementary-material") {
			label := strings.TrimSpace(n.child("label").plain() + " " + n.child("caption").plain())
			add := func(n *markerXML) {
				if href := strings.TrimSpace(n.attr("href")); href != "" {
					result.attachments = append(result.attachments, markerAttachment{href, label})
				}
			}
			add(n)
			n.descendants(func(c *markerXML) bool {
				if c.name == "media" || c.name == "ext-link" || c.name == "graphic" {
					add(c)
				}
				return true
			})
			return false
		}
		return true
	})
	return result, nil
}

func markerOpenEnded(text string) bool {
	text = strings.ToLower(text)
	for _, phrase := range []string{"and so forth", "and others", "among others", "such as ", "for example", "e.g.", "etc."} {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

func newMarkerPassage(source string, section []string, anchor string, number int, text string) markerPassage {
	return markerPassage{source, section, anchor, number, text, markerOpenEnded(text)}
}

func markerPlainArticle(data []byte, source string) (markerArticle, error) {
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return markerArticle{}, errors.New("expected UTF-8 article text")
	}
	var article markerArticle
	for i, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if text := strings.TrimSpace(line); text != "" {
			article.passages = append(article.passages, newMarkerPassage(source, nil, "", i+1, text))
		}
	}
	return article, nil
}

func parseMarkerAbstract(data []byte, pmid, source string) (markerArticle, error) {
	root, err := readMarkerXML(data)
	if err != nil {
		return markerArticle{}, err
	}
	for _, entry := range root.child("PubmedArticleSet").children {
		citation := entry.child("MedlineCitation")
		if citation.child("PMID").plain() != pmid {
			continue
		}
		article := citation.child("Article")
		out := markerArticle{title: article.child("ArticleTitle").plain()}
		i := 0
		for _, part := range article.child("Abstract").children {
			if part.name != "AbstractText" {
				continue
			}
			i++
			section := []string{"Abstract"}
			if label := part.attr("Label"); label != "" {
				section = append(section, label)
			}
			if text := part.plain(); text != "" {
				out.passages = append(out.passages, newMarkerPassage(source, section, "", i, text))
			}
		}
		return out, nil
	}
	return markerArticle{}, fmt.Errorf("PubMed record %s not found in the response", pmid)
}

var markerPMCAsset = regexp.MustCompile(`^/articles/(?:instance/[0-9]+|PMC[0-9]+)/bin/`)

func markerHTMLArticle(data []byte, source string) (markerArticle, error) {
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return markerArticle{}, err
	}
	body := findArticleBody(doc)
	if body == nil {
		return markerArticle{}, errors.New("saved HTML does not contain a PMC main article body")
	}
	var result markerArticle
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && n.Data == "meta" {
			switch flyAttr(n, "name") {
			case "citation_title":
				result.title = flyAttr(n, "content")
			case "citation_pmid":
				result.pmid = flyAttr(n, "content")
			case "citation_pmcid":
				result.pmcid = flyAttr(n, "content")
			}
		}
	}
	var walk func(*html.Node, []string, string, *int)
	walk = func(n *html.Node, section []string, anchor string, number *int) {
		if id := flyAttr(n, "id"); id != "" {
			anchor = id
		}
		if n.Data == "section" {
			for child := range n.ChildNodes() {
				switch child.Data {
				case "h1", "h2", "h3", "h4", "h5", "h6":
					section = append(append([]string(nil), section...), flyText(child))
					i := 0
					number = &i
				}
			}
		}
		if n.Data == "p" || n.Data == "figcaption" {
			if text := flyText(n); text != "" {
				(*number)++
				result.passages = append(result.passages, newMarkerPassage(source, section, anchor, *number, text))
			}
			return
		}
		if n.Data == "table" {
			return // JATS is the supported structured format for inline tables.
		}
		for child := range n.ChildNodes() {
			if child.Type == html.ElementNode {
				walk(child, section, anchor, number)
			}
		}
	}
	i := 0
	walk(body, nil, "", &i)
	for n := range body.Descendants() {
		if n.Type != html.ElementNode || n.Data != "a" {
			continue
		}
		href := flyAttr(n, "href")
		u, err := url.Parse(href)
		if err == nil && (u.Host == "" || u.Hostname() == "pmc.ncbi.nlm.nih.gov") && markerPMCAsset.MatchString(u.Path) {
			result.attachments = append(result.attachments, markerAttachment{href, flyText(n)})
		}
	}
	return result, nil
}
