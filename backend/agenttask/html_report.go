package agenttask

import (
	"bytes"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

// Keep report layout and static SVG. Navigation and active elements from the
// model's document are discarded before the file can be shared or downloaded.
const reportElements = "html head body title style header footer main article section aside nav div span h1 h2 h3 h4 h5 h6 p br hr strong b em i u s small sup sub mark blockquote pre code ul ol li dl dt dd figure figcaption table caption colgroup col thead tbody tfoot tr th td a img details summary"
const reportSVGElements = "svg g defs symbol path rect circle ellipse line polyline polygon text tspan title desc clippath mask lineargradient radialgradient stop"
const reportAttributes = "id class style title lang dir role aria-label aria-hidden href src alt width height colspan rowspan scope span open start value viewbox preserveaspectratio d x y x1 x2 y1 y2 cx cy r rx ry points fill fill-opacity fill-rule stroke stroke-width stroke-linecap stroke-linejoin stroke-opacity opacity transform offset stop-color stop-opacity gradientunits gradienttransform text-anchor dominant-baseline font-size font-family clip-path mask"

// The policy also covers URLs inside CSS and SVG presentation attributes.
const htmlPolicy = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; form-action 'none'; base-uri 'none'"

func selfContainedHTML(content string) ([]byte, error) {
	doc, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return nil, err
	}
	filterReportChildren(doc)
	out := bytes.NewBufferString("<!doctype html>")
	err = html.Render(out, doc)
	return out.Bytes(), err
}

func filterReportChildren(parent *html.Node) {
	for node := parent.FirstChild; node != nil; {
		next := node.NextSibling
		switch {
		case node.Type == html.TextNode:
		case node.Type == html.ElementNode && reportElementAllowed(node):
			filterReportAttributes(node)
			filterReportChildren(node)
			if node.Namespace == "" && node.Data == "head" {
				node.InsertBefore(&html.Node{Type: html.ElementNode, Data: "meta", Attr: []html.Attribute{
					{Key: "charset", Val: "utf-8"},
				}}, node.FirstChild)
				node.InsertBefore(&html.Node{Type: html.ElementNode, Data: "meta", Attr: []html.Attribute{
					{Key: "http-equiv", Val: "Content-Security-Policy"}, {Key: "content", Val: htmlPolicy},
				}}, node.FirstChild)
			}
		default:
			parent.RemoveChild(node)
		}
		node = next
	}
}

func reportElementAllowed(node *html.Node) bool {
	switch node.Namespace {
	case "":
		return reportListed(reportElements, node.Data)
	case "svg":
		return reportListed(reportSVGElements, node.Data)
	default:
		return false
	}
}

func reportListed(list, item string) bool {
	return strings.Contains(" "+list+" ", " "+strings.ToLower(item)+" ")
}

func filterReportAttributes(node *html.Node) {
	attrs := node.Attr[:0]
	for _, attr := range node.Attr {
		if attr.Namespace != "" || !reportListed(reportAttributes, attr.Key) {
			continue
		}
		switch attr.Key {
		case "href":
			if node.Data != "a" || node.Namespace != "" || !reportLink(attr.Val) {
				continue
			}
		case "src":
			if node.Data != "img" || node.Namespace != "" || !reportImage(attr.Val) {
				continue
			}
		}
		attrs = append(attrs, attr)
	}
	if node.Namespace == "" && node.Data == "a" {
		attrs = append(attrs, html.Attribute{Key: "target", Val: "_blank"}, html.Attribute{Key: "rel", Val: "noopener noreferrer"})
	}
	node.Attr = attrs
}

func reportLink(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.User != nil {
		return false
	}
	if strings.HasPrefix(raw, "#") {
		return true
	}
	return (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Hostname() != ""
}

func reportImage(raw string) bool {
	media, _, ok := strings.Cut(strings.ToLower(strings.TrimSpace(raw)), ";base64,")
	return ok && reportListed("data:image/png data:image/jpeg data:image/gif data:image/webp", media)
}
