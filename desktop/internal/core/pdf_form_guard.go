package core

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

var errFormSyntax = errors.New("PDF 页面 Form 调用或边界无法核实")

// Only follow actually invoked XObjects. Never decode embedded image pixels
// and never visit a Form just because a document lists it as an unused resource.
// Inline images are binary: do not scan their bytes as PDF instructions.
func invokedXObjects(content []byte, use func(string) error) error {
	var name string
	for i := 0; i < len(content); {
		i = formSpace(content, i)
		if i == len(content) {
			break
		}
		switch content[i] {
		case '/':
			var e error
			name, i, e = formName(content, i)
			if e != nil {
				return e
			}
		case '(', '<', '[':
			var e error
			i, e = skipFormOperand(content, i, 0)
			if e != nil {
				return e
			}
			name = ""
		default:
			start := i
			for i < len(content) && !formDelimiter(content[i]) {
				i++
			}
			if i == start {
				return errFormSyntax
			}
			op := string(content[start:i])
			if op == "Do" {
				if name == "" {
					return errFormSyntax
				}
				if e := use(name); e != nil {
					return e
				}
			}
			if op == "BI" {
				var e error
				i, e = skipFormInlineImage(content, i)
				if e != nil {
					return e
				}
			}
			name = ""
		}
	}
	return nil
}
func formDelimiter(b byte) bool {
	return pdfWhitespace(b) || bytes.IndexByte([]byte("()<>[]{}/%"), b) >= 0
}
func formSpace(b []byte, i int) int {
	for i < len(b) {
		if pdfWhitespace(b[i]) {
			i++
			continue
		}
		if b[i] == '%' {
			for i < len(b) && b[i] != '\n' && b[i] != '\r' {
				i++
			}
			continue
		}
		break
	}
	return i
}
func formName(b []byte, i int) (string, int, error) {
	i++
	a := i
	for i < len(b) && !formDelimiter(b[i]) {
		i++
	}
	if i == a {
		return "", i, errFormSyntax
	}
	s, e := types.DecodeName(string(b[a:i]))
	if e != nil {
		return "", i, errFormSyntax
	}
	return s, i, nil
}

// Skip a complete literal string, hex string, array or inline dictionary;
// operators inside operands or comments are never executable Do tokens.
func skipFormOperand(b []byte, i, depth int) (int, error) {
	if depth > 64 || i >= len(b) {
		return i, errFormSyntax
	}
	switch b[i] {
	case '(':
		nesting := 1
		i++
		for i < len(b) {
			c := b[i]
			i++
			if c == '\\' {
				if i < len(b) {
					i++
				}
				continue
			}
			if c == '(' {
				nesting++
				if nesting > 64 {
					return i, errFormSyntax
				}
			}
			if c == ')' {
				nesting--
				if nesting == 0 {
					return i, nil
				}
			}
		}
	case '<':
		if i+1 < len(b) && b[i+1] == '<' {
			return skipFormComposite(b, i+2, depth, ">>")
		}
		if end := bytes.IndexByte(b[i+1:], '>'); end >= 0 {
			return i + end + 2, nil
		}
	case '[':
		return skipFormComposite(b, i+1, depth, "]")
	}
	return i, errFormSyntax
}
func skipFormComposite(b []byte, i, depth int, end string) (int, error) {
	for i < len(b) {
		i = formSpace(b, i)
		if bytes.HasPrefix(b[i:], []byte(end)) {
			return i + len(end), nil
		}
		if i >= len(b) {
			break
		}
		switch b[i] {
		case '(', '<', '[':
			var e error
			i, e = skipFormOperand(b, i, depth+1)
			if e != nil {
				return i, e
			}
		case '/':
			_, j, e := formName(b, i)
			if e != nil {
				return i, e
			}
			i = j
		default:
			a := i
			for i < len(b) && !formDelimiter(b[i]) {
				i++
			}
			if a == i {
				return i, errFormSyntax
			}
		}
	}
	return i, errFormSyntax
}
func finishFormInline(b []byte, i int) (int, error) {
	if i >= len(b) || !pdfWhitespace(b[i]) {
		return i, errFormSyntax
	}
	for i < len(b) && pdfWhitespace(b[i]) {
		i++
	}
	if i+2 > len(b) || string(b[i:i+2]) != "EI" || (i+2 < len(b) && !formDelimiter(b[i+2])) {
		return i, errFormSyntax
	}
	return i + 2, nil
}

// Safe lengths for common unfiltered inline images and terminator-based ASCII
// wrappers. Binary filters with ambiguous boundaries are not guessed when a
// page also has XObjects; the tool reports an unverified page instead.
func skipFormInlineImage(b []byte, i int) (int, error) {
	kv := map[string]string{}
	for {
		i = formSpace(b, i)
		if i+2 <= len(b) && string(b[i:i+2]) == "ID" && (i+2 == len(b) || pdfWhitespace(b[i+2])) {
			i += 2
			break
		}
		if i >= len(b) || b[i] != '/' || len(kv) > 32 {
			return i, errFormSyntax
		}
		k, j, e := formName(b, i)
		if e != nil {
			return i, e
		}
		i = formSpace(b, j)
		if i >= len(b) {
			return i, errFormSyntax
		}
		var v string
		if b[i] == '/' {
			raw, n, e := formName(b, i)
			if e != nil {
				return i, e
			}
			v = "/" + raw
			i = n
		} else {
			// Simple scalar values only. For complex dictionaries, fail closed
			// without searching arbitrary compressed bytes for a possible EI.
			a := i
			for i < len(b) && !formDelimiter(b[i]) {
				i++
			}
			if a == i {
				return i, errFormSyntax
			}
			v = string(b[a:i])
		}
		if _, exists := kv[k]; exists {
			return i, errFormSyntax
		}
		kv[k] = v
	}
	if i >= len(b) || !pdfWhitespace(b[i]) {
		return i, errFormSyntax
	}
	if b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n' {
		i += 2
	} else {
		i++
	}
	get := func(a, k string) string {
		if x := kv[a]; x != "" {
			return x
		}
		return kv[k]
	}
	switch get("F", "Filter") {
	case "/A85", "/ASCII85Decode":
		n := bytes.Index(b[i:], []byte("~>"))
		if n < 0 {
			return i, errFormSyntax
		}
		return finishFormInline(b, i+n+2)
	case "/AHx", "/ASCIIHexDecode":
		n := bytes.IndexByte(b[i:], '>')
		if n < 0 {
			return i, errFormSyntax
		}
		return finishFormInline(b, i+n+1)
	case "":
		width, e := strconv.ParseInt(get("W", "Width"), 10, 32)
		if e != nil {
			return i, errFormSyntax
		}
		height, e := strconv.ParseInt(get("H", "Height"), 10, 32)
		if e != nil {
			return i, errFormSyntax
		}
		channels, bpc := int64(1), int64(1)
		if get("IM", "ImageMask") != "true" {
			bpc, e = strconv.ParseInt(get("BPC", "BitsPerComponent"), 10, 32)
			if e != nil {
				return i, errFormSyntax
			}
			switch get("CS", "ColorSpace") {
			case "/G", "/DeviceGray":
				channels = 1
			case "/RGB", "/DeviceRGB":
				channels = 3
			case "/CMYK", "/DeviceCMYK":
				channels = 4
			default:
				return i, errFormSyntax
			}
		}
		if width < 1 || height < 1 || width > 100000 || height > 100000 || bpc < 1 || bpc > 16 {
			return i, errFormSyntax
		}
		size := (width*channels*bpc + 7) / 8 * height
		if size > int64(len(b)-i) {
			return i, errFormSyntax
		}
		return finishFormInline(b, i+int(size))
	}
	return i, errors.New("页面含无法可靠区分边界的内联图像及 XObject，未核实 Form 调用")
}

const formDepthLimit = 32
const formInvocationLimit = 20000

func checkInvokedForms(ctx *model.Context, content []byte, resources types.Dict, remaining *int64, active map[types.IndirectRef]bool, depth int, count *int) error {
	if depth > formDepthLimit {
		return errors.New("嵌套 Form 超过 32 层")
	}
	if resources == nil {
		return nil
	}
	raw, present := resources.Find("XObject")
	if !present || raw == nil {
		return nil
	} // No possible nested Form in this resource scope.
	objects, e := ctx.DereferenceDict(raw)
	if e != nil || objects == nil {
		return errFormSyntax
	}
	return invokedXObjects(content, func(name string) error {
		*count++
		if *count > formInvocationLimit {
			return errors.New("页面 XObject 调用数量超过上限")
		}
		ref, ok := objects[name].(types.IndirectRef)
		if !ok {
			return fmt.Errorf("页面调用的资源 %q 无法核实", name)
		}
		if active[ref] {
			return errors.New("嵌套 Form 存在循环调用")
		}
		stream, _, e := ctx.DereferenceStreamDict(ref)
		if e != nil || stream == nil {
			return fmt.Errorf("页面调用的资源 %q 缺失", name)
		}
		subtype := stream.Subtype()
		if subtype == nil {
			return errFormSyntax
		}
		if *subtype == "Image" {
			return nil
		}
		if *subtype != "Form" {
			return fmt.Errorf("不支持核实 XObject 类型 %q", *subtype)
		}
		decoded, e := decodeCheckedPageStream(*stream, *remaining)
		if e != nil {
			return fmt.Errorf("嵌套 Form %q 无法核实：%w", name, e)
		}
		*remaining -= int64(len(decoded))
		local := resources
		if raw, ok := stream.Find("Resources"); ok {
			local, e = ctx.DereferenceDict(raw)
			if e != nil || local == nil {
				return errFormSyntax
			}
		}
		active[ref] = true
		e = checkInvokedForms(ctx, decoded, local, remaining, active, depth+1, count)
		delete(active, ref)
		return e
	})
}
