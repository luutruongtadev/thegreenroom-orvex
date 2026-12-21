package bpmn

import (
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

func parseMultiInstance(d *xml.Decoder, start xml.StartElement, language string) (*ir.MultiInstance, error) {
	loop := &ir.MultiInstance{}
	for _, a := range start.Attr {
		switch {
		case a.Name.Space == "xmlns" || a.Name.Local == "xmlns":
		case a.Name.Space == "" && a.Name.Local == "id":
		case a.Name.Space == "" && a.Name.Local == "isSequential":
			switch a.Value {
			case "true", "1":
				loop.Sequential = true
			case "false", "0":
			default:
				return nil, fmt.Errorf("invalid isSequential %q", a.Value)
			}
		case a.Name == (xml.Name{Space: camunda, Local: "collection"}):
			loop.Collection = strings.TrimSpace(a.Value)
		case a.Name == (xml.Name{Space: camunda, Local: "elementVariable"}):
			loop.Item = strings.TrimSpace(a.Value)
		default:
			return nil, fmt.Errorf("unsupported multi-instance attribute %s", a.Name.Local)
		}
	}
	var body struct {
		Cardinality []struct {
			Text  string     `xml:",chardata"`
			Other []struct{} `xml:",any"`
		} `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL loopCardinality"`
		Until []struct {
			Text     string     `xml:",chardata"`
			Language string     `xml:"language,attr"`
			Other    []struct{} `xml:",any"`
		} `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL completionCondition"`
		Extensions []struct {
			Loops []struct {
				Attrs    []xml.Attr `xml:",any,attr"`
				Children []struct{} `xml:",any"`
			} `xml:"http://camunda.org/schema/zeebe/1.0 loopCharacteristics"`
			Other []struct{ XMLName xml.Name } `xml:",any"`
		} `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL extensionElements"`
		Other []struct{ XMLName xml.Name } `xml:",any"`
	}
	if err := d.DecodeElement(&body, &start); err != nil {
		return nil, err
	}
	if len(body.Other) > 0 || len(body.Cardinality) > 1 || len(body.Extensions) > 1 || len(body.Until) > 1 {
		return nil, fmt.Errorf("unsupported multi-instance body")
	}
	if len(body.Until) == 1 && strings.TrimSpace(body.Until[0].Text) != "" {
		if len(body.Until[0].Other) > 0 {
			return nil, fmt.Errorf("unsupported multi-instance completion condition")
		}
		loop.Until = &expression.Expression{Language: language, Source: strings.TrimSpace(body.Until[0].Text)}
		if l := body.Until[0].Language; l != "" {
			loop.Until.Language = l
		}
	}
	if len(body.Cardinality) == 1 {
		if len(body.Cardinality[0].Other) > 0 {
			return nil, fmt.Errorf("unsupported multi-instance cardinality element")
		}
		loop.Cardinality = strings.TrimSpace(body.Cardinality[0].Text)
	}
	if len(body.Extensions) == 1 {
		ext := body.Extensions[0]
		if len(ext.Loops) != 1 || len(ext.Other) > 0 || len(ext.Loops[0].Children) > 0 || loop.Collection != "" || loop.Item != "" || loop.Cardinality != "" {
			return nil, fmt.Errorf("unsupported multi-instance extensions")
		}
		loop.Zeebe = true
		for _, a := range ext.Loops[0].Attrs {
			if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
				continue
			}
			if a.Name.Space != "" {
				return nil, fmt.Errorf("unsupported multi-instance attribute %s", a.Name.Local)
			}
			switch a.Name.Local {
			case "inputCollection":
				loop.Collection = strings.TrimSpace(a.Value)
			case "inputElement":
				loop.Item = strings.TrimSpace(a.Value)
			case "outputCollection":
				loop.OutputCollection = strings.TrimSpace(a.Value)
			case "outputElement":
				loop.OutputElement = strings.TrimSpace(a.Value)
			default:
				return nil, fmt.Errorf("unsupported multi-instance attribute %s", a.Name.Local)
			}
		}
	}
	if (loop.Collection == "") == (loop.Cardinality == "") || loop.Cardinality != "" && loop.Item != "" {
		return nil, fmt.Errorf("unsupported multi-instance collection/cardinality binding")
	}
	if (loop.OutputCollection == "") != (loop.OutputElement == "") {
		return nil, fmt.Errorf("multi-instance output needs outputCollection and outputElement")
	}
	return loop, nil
}
