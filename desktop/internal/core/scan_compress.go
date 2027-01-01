package core

// Opt-in lossy scan compression. Never rasterize a composite or
// searchable PDF into a new page. Only replace a verified ordinary
// raster XObject in its existing reference, leaving page geometry,
// content operators and the source file untouched.
import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/ascii85"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	drawx "golang.org/x/image/draw"
)

const (
	scanCompressInputLimit    int64 = 128 << 20
	scanCompressPageLimit           = 200
	scanCompressImagePixels   int64 = 40000000
	scanCompressTotalPixels   int64 = 1000000000
	scanCompressContentBytes  int64 = 1 << 20
	scanCompressMetadataBytes int64 = 4 << 20
)

var ErrScanCompressionCancelled = errors.New("已取消扫描图片压缩，未发布副本")

type ScanCompressionInfo struct {
	Version        string
	SourceBytes    int64
	Pages, Images  int
	MinDPI, MaxDPI float64 // lower of the two physical placement axes, not acquisition DPI
}
type ScanCompressionResult struct {
	Saved, Cancelled, MeasuredCandidate                  bool
	SourceBytes, OutputBytes                             int64
	Pages, ChangedImages, ChangedPages                   int
	BeforeMinDPI, BeforeMaxDPI, AfterMinDPI, AfterMaxDPI float64
	Dir, FileName, Message                               string
}
type scanProfile struct {
	DPI     int
	Quality int
}

func scanCompressionProfile(id string) (scanProfile, error) {
	switch id {
	case "clear":
		return scanProfile{300, 92}, nil
	case "balanced":
		return scanProfile{200, 85}, nil
	case "compact":
		return scanProfile{150, 76}, nil
	}
	return scanProfile{}, errors.New("请选择有效的扫描压缩质量")
}

type scanImagePlan struct {
	ref                types.IndirectRef
	entry              *model.XRefTableEntry
	stream             types.StreamDict
	w, h               int
	space, filter      string
	interpolate        *bool
	maxAxisX, maxAxisY float64 // maximum required physical placement over all uses, points
	hash               [32]byte
	newW, newH         int
	newHash            [32]byte
	changed            bool
}
type scanPagePlan struct {
	media, crop         [4]float64
	rotate              int
	matrix              [6]float64
	content, rawContent [32]byte
	resource            string
	image               *scanImagePlan
	axisX, axisY        float64
}
type scanDocument struct {
	ctx    *model.Context
	pages  []scanPagePlan
	images []*scanImagePlan
}

func scanCancel(fn func() bool) bool { return fn != nil && fn() }
func scanFallback(why string) error {
	return errors.New(why + "。不适合有损扫描压缩；请保留原件，普通未受保护 PDF 可使用结构优化")
}
func scanReadSource(f File) ([]byte, string, error) {
	if !strings.EqualFold(filepath.Ext(f.Path), ".pdf") || f.Size < 1 || f.Size > scanCompressInputLimit {
		return nil, "", errors.New("请选择一份 128 MiB 以内的 PDF")
	}
	h, _, e := openWatchFile(f.Path)
	if e != nil {
		return nil, "", errors.New("源文件不可读或正在编辑，请重新扫描")
	}
	defer h.Close()
	before, e := h.Stat()
	if e != nil || before.Size() != f.Size || !before.Mode().IsRegular() {
		return nil, "", errors.New("源文件状态已改变，请重新选择")
	}
	data, e := io.ReadAll(io.LimitReader(h, before.Size()+1))
	if e != nil {
		return nil, "", errors.New("无法完整读取 PDF")
	}
	after, e := h.Stat()
	current, e2 := os.Lstat(f.Path)
	if e != nil || e2 != nil || !current.Mode().IsRegular() || !os.SameFile(before, current) || !before.ModTime().Equal(after.ModTime()) || !before.ModTime().Equal(current.ModTime()) || after.Size() != before.Size() || current.Size() != before.Size() || int64(len(data)) != before.Size() {
		return nil, "", errors.New("读取时源文件已改变，请重新扫描")
	}
	digest := sha256.Sum256(data)
	pathDigest := sha256.Sum256([]byte(f.Path))
	hash := sha256.New()
	hash.Write([]byte("DocTrans-scan-compression-v1\x00"))
	hash.Write(pathDigest[:])
	hash.Write(digest[:])
	return data, hex.EncodeToString(hash.Sum(nil)), nil
}

// Only plain / Flate data (optional ASCII85 on page CONTENT streams).
// Input and decoded lengths are bounded; image predictors, matrices and
// color management cannot be accidentally interpreted as plain pixels.
func scanDecodeStream(s types.StreamDict, limit int64, ascii bool) ([]byte, error) {
	var r io.Reader = bytes.NewReader(s.Raw)
	pipeline := s.FilterPipeline
	if ascii && len(pipeline) > 0 && (pipeline[0].Name == "ASCII85Decode" || pipeline[0].Name == "A85") {
		if len(pipeline[0].DecodeParms) != 0 {
			return nil, errors.New("ASCII85 参数未支持")
		}
		b := bytes.TrimRight(s.Raw, " \t\r\n\f\x00")
		if !bytes.HasSuffix(b, []byte("~>")) {
			return nil, errors.New("ASCII85 流不完整")
		}
		r = ascii85.NewDecoder(bytes.NewReader(b[:len(b)-2]))
		pipeline = pipeline[1:]
	}
	switch {
	case len(pipeline) == 0:
	case len(pipeline) == 1 && (pipeline[0].Name == "FlateDecode" || pipeline[0].Name == "Fl") && len(pipeline[0].DecodeParms) == 0:
		z, e := zlib.NewReader(r)
		if e != nil {
			return nil, e
		}
		defer z.Close()
		r = z
	default:
		return nil, errors.New("复杂流编码或预测参数暂不支持")
	}
	b, e := io.ReadAll(io.LimitReader(r, limit+1))
	if e != nil || int64(len(b)) > limit {
		return nil, errors.New("解码失败或超过安全长度")
	}
	return b, nil
}
func scanContent(ctx *model.Context, page int, d types.Dict) ([]byte, [32]byte, error) {
	var empty [32]byte
	if e := checkIndexPageContent(ctx, page); e != nil {
		return nil, empty, errors.New("页面内容流无法完整核实")
	}
	obj, ok := d.Find("Contents")
	if !ok {
		return nil, empty, errors.New("无页面扫描图")
	}
	v, e := ctx.Dereference(obj)
	if e != nil {
		return nil, empty, e
	}
	var streams []types.StreamDict
	switch x := v.(type) {
	case types.StreamDict:
		streams = append(streams, x)
	case types.Array:
		if len(x) > 32 {
			return nil, empty, errors.New("复杂内容流分段")
		}
		for _, o := range x {
			s, _, e := ctx.DereferenceStreamDict(o)
			if e != nil || s == nil {
				return nil, empty, errors.New("页面内容引用异常")
			}
			streams = append(streams, *s)
		}
	default:
		return nil, empty, errors.New("页面内容结构不支持")
	}
	var out bytes.Buffer
	h := sha256.New()
	for _, s := range streams {
		b, e := scanDecodeStream(s, scanCompressContentBytes-int64(out.Len()), true)
		if e != nil {
			return nil, empty, e
		}
		if out.Len() > 0 && len(b) > 0 && !pdfScanWhitespace(out.Bytes()[out.Len()-1]) && !pdfScanWhitespace(b[0]) {
			return nil, empty, errors.New("无法确认内容流分段的操作符边界")
		}
		out.Write(b)
		rawHash := sha256.Sum256(s.Raw)
		h.Write(rawHash[:])
	}
	copy(empty[:], h.Sum(nil))
	return out.Bytes(), empty, nil
}
func pdfScanWhitespace(b byte) bool {
	return b == 0 || b == 9 || b == 10 || b == 12 || b == 13 || b == 32
}

// Extremely narrow grammar: only balanced state saves/restores, finite
// affine placements, and exactly one directly named image paint. No
// BT/ET, BMC/BDC, clipping, gs, inline images, path painting or hidden
// OCR is accepted. PDFium independently confirms the actual image object.
func scanImageResourceName(contents []byte) (string, error) {
	clean := make([]byte, 0, len(contents))
	for i := 0; i < len(contents); i++ {
		c := contents[i]
		if c == '%' {
			for i+1 < len(contents) && contents[i+1] != '\n' && contents[i+1] != '\r' {
				i++
			}
			clean = append(clean, ' ')
			continue
		}
		if pdfScanWhitespace(c) {
			clean = append(clean, ' ')
			continue
		}
		if c < 33 || c > 126 {
			return "", errors.New("内容操作符超出普通扫描图范围")
		}
		clean = append(clean, c)
	}
	tokens := strings.Fields(string(clean))
	if len(tokens) == 0 || len(tokens) > 128 {
		return "", errors.New("复杂或空白页面内容")
	}
	depth, argc, painted, matrices := 0, 0, 0, 0
	pending, name := "", ""
	bad := func() (string, error) {
		return "", errors.New("页面不是单张普通扫描图：包含文字/OCR、复杂图层或未支持的绘制操作")
	}
	for _, token := range tokens {
		switch token {
		case "q":
			if argc != 0 || pending != "" || depth >= 16 {
				return bad()
			}
			depth++
		case "Q":
			if argc != 0 || pending != "" || depth <= 0 {
				return bad()
			}
			depth--
		case "cm":
			if argc != 6 || pending != "" || painted != 0 {
				return bad()
			}
			argc = 0
			matrices++
		case "Do":
			if argc != 0 || pending == "" || painted != 0 || matrices == 0 {
				return bad()
			}
			name = pending
			pending = ""
			painted++
		default:
			if strings.HasPrefix(token, "/") {
				if argc != 0 || pending != "" || painted != 0 || len(token) < 2 || strings.IndexFunc(token[1:], func(r rune) bool {
					return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
				}) >= 0 {
					return bad()
				}
				pending = token[1:]
				continue
			}
			if pending != "" || argc >= 6 || painted != 0 {
				return bad()
			}
			numeric := token
			if numeric[0] == '+' || numeric[0] == '-' {
				numeric = numeric[1:]
			}
			if numeric == "" || strings.Count(numeric, ".") > 1 || strings.IndexFunc(numeric, func(r rune) bool { return !(r >= '0' && r <= '9' || r == '.') }) >= 0 {
				return bad()
			}
			f, e := strconv.ParseFloat(token, 64)
			if e != nil || math.IsInf(f, 0) || math.IsNaN(f) || math.Abs(f) > 1e6 {
				return bad()
			}
			argc++
		}
	}
	if argc != 0 || pending != "" || depth != 0 || painted != 1 {
		return bad()
	}
	return name, nil
}

func scanGuardContext(ctx *model.Context) error {
	if ctx.Encrypt != nil || ctx.E != nil {
		return errors.New("PDF 已加密，未尝试密码、解密或改写；请保留原件")
	}
	if _, e := ctx.Catalog(); e != nil {
		return scanFallback("文档目录无法核实")
	}
	if e := checkPDFRewrite(ctx); e != nil {
		return e
	}
	for _, k := range []string{"AcroForm", "XFA", "Collection", "OCProperties", "OpenAction", "AA", "AF", "StructTreeRoot", "MarkInfo", "OutputIntents", "Perms", "Extensions"} {
		if _, ok := ctx.RootDict.Find(k); ok {
			return scanFallback("文档包含表单、图层、交互、关联文件、标记或颜色/输出规范")
		}
	}
	if obj, ok := ctx.RootDict.Find("Names"); ok {
		d, e := ctx.DereferenceDict(obj)
		if e != nil {
			return scanFallback("名称目录无法核实")
		}
		for _, k := range []string{"EmbeddedFiles", "JavaScript"} {
			if _, ok := d.Find(k); ok {
				return scanFallback("含嵌入附件或脚本")
			}
		}
	}
	if obj, ok := ctx.RootDict.Find("Metadata"); ok {
		sd, _, e := ctx.DereferenceStreamDict(obj)
		if e != nil || sd == nil {
			return scanFallback("无法核实文档元数据")
		}
		data, e := scanDecodeStream(*sd, scanCompressMetadataBytes, true)
		if e != nil {
			return scanFallback("元数据编码或长度无法核实")
		}
		text := strings.ToLower(strings.ReplaceAll(string(data), "\x00", ""))
		for _, v := range []string{"pdfa/ns/id", "pdfua/ns/id", "pdfx/ns/id", "pdfaid:", "pdfuaid:", "pdfxid:"} {
			if strings.Contains(text, v) {
				return scanFallback("文档声明 PDF/A、PDF/UA 或 PDF/X 标准")
			}
		}
	}
	if ctx.Info != nil {
		d, e := ctx.DereferenceDict(*ctx.Info)
		if e != nil {
			return scanFallback("文档信息无法核实")
		}
		for _, k := range []string{"GTS_PDFXVersion", "GTS_PDFA1Version", "GTS_PDFXConformance"} {
			if _, ok := d.Find(k); ok {
				return scanFallback("文档声明输出标准")
			}
		}
	}
	// Associated files, actions and special types can also be referenced
	// outside the catalog. Inspect resolved parsed dictionaries, including
	// stream dictionaries, rather than searching raw content for tokens.
	for _, entry := range ctx.Table {
		if entry == nil || entry.Free {
			continue
		}
		var d types.Dict
		switch obj := entry.Object.(type) {
		case types.Dict:
			d = obj
		case types.StreamDict:
			d = obj.Dict
		}
		if d == nil {
			continue
		}
		for _, k := range []string{"AF", "EF", "AA", "JS", "OC", "StructParent", "StructParents"} {
			if _, ok := d.Find(k); ok {
				return scanFallback("含附加文件、交互、可选内容或标记结构")
			}
		}
		for _, k := range []string{"Type", "Subtype", "S"} {
			obj, ok := d.Find(k)
			if !ok {
				continue
			}
			v, e := ctx.Dereference(obj)
			if e != nil {
				return scanFallback("无法核实特殊对象")
			}
			if n, ok := v.(types.Name); ok {
				switch n {
				case "EmbeddedFile", "Filespec", "FileAttachment", "RichMedia", "JavaScript", "Launch", "SubmitForm", "ImportData", "Rendition", "SetOCGState", "OCG", "OCMD", "3D", "Movie", "Sound":
					return scanFallback("含附件、脚本、媒体或复杂交互对象")
				}
			}
		}
	}
	return nil
}

func scanNoSpecialJPEG(b []byte) bool {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return false
	}
	// ICC and unusual Adobe transforms can change meaning when the JPEG
	// is re-encoded without its profile. Only accept ordinary 8-bit DCT.
	for i := 2; i < len(b); {
		if b[i] != 0xff {
			return false
		}
		for i < len(b) && b[i] == 0xff {
			i++
		}
		if i >= len(b) {
			return false
		}
		marker := b[i]
		i++
		if marker == 0xda {
			end := bytes.TrimRight(b, " \t\r\n\f\x00")
			return len(end) >= 2 && end[len(end)-2] == 0xff && end[len(end)-1] == 0xd9
		}
		if i+2 > len(b) {
			return false
		}
		n := int(b[i])*256 + int(b[i+1])
		if n < 2 || i+n > len(b) {
			return false
		}
		seg := b[i+2 : i+n]
		if marker == 0xe2 && bytes.HasPrefix(seg, []byte("ICC_PROFILE")) {
			return false
		}
		if marker == 0xee && bytes.HasPrefix(seg, []byte("Adobe")) && (len(seg) < 12 || seg[11] != 1) {
			return false
		}
		i += n
	}
	return false
}
func scanImageHeader(ctx *model.Context, ref types.IndirectRef) (*scanImagePlan, error) {
	entry, ok := ctx.FindTableEntryForIndRef(&ref)
	if !ok || entry == nil || entry.Free || entry.Generation == nil || *entry.Generation != ref.GenerationNumber.Value() {
		return nil, errors.New("图像对象引用无法核实")
	}
	s, ok := entry.Object.(types.StreamDict)
	if !ok {
		return nil, errors.New("页面资源不是普通图像流")
	}
	if t := s.Type(); t == nil || *t != "XObject" {
		return nil, errors.New("不是图像 XObject")
	}
	if t := s.Subtype(); t == nil || *t != "Image" {
		return nil, errors.New("存在嵌套表单或复杂页面资源")
	}
	for k := range s.Dict {
		switch k {
		case "Type", "Subtype", "Width", "Height", "BitsPerComponent", "ColorSpace", "Length", "Filter", "Interpolate":
		default:
			return nil, errors.New("图像含蒙版、解码参数、专用颜色或其他复杂属性")
		}
	}
	w, h, bpc, cs := s.IntEntry("Width"), s.IntEntry("Height"), s.IntEntry("BitsPerComponent"), s.NameEntry("ColorSpace")
	if w == nil || h == nil || bpc == nil || cs == nil || *w < 1 || *h < 1 || *w > 20000 || *h > 20000 || *bpc != 8 || (*cs != "DeviceGray" && *cs != "DeviceRGB") || int64(*w) > scanCompressImagePixels/int64(*h) {
		return nil, errors.New("仅支持每张 4000 万像素且单边 20000 像素以内的普通 8 位 RGB 或灰度图；不转换 CMYK/ICC/二值编码")
	}
	var filter string
	switch {
	case len(s.FilterPipeline) == 0:
		filter = "raw"
	case len(s.FilterPipeline) == 1 && len(s.FilterPipeline[0].DecodeParms) == 0:
		switch s.FilterPipeline[0].Name {
		case "DCTDecode", "DCT":
			filter = "jpeg"
		case "FlateDecode", "Fl":
			filter = "flate"
		}
	}
	if filter == "" {
		return nil, errors.New("图像编码不属于普通 JPEG 或无复杂预测参数的原始/Flate 图像")
	}
	var interp *bool
	if _, set := s.Find("Interpolate"); set {
		interp = s.BooleanEntry("Interpolate")
		if interp == nil {
			return nil, errors.New("图像插值属性无法核实")
		}
	}
	if filter == "jpeg" {
		cfg, e := jpeg.DecodeConfig(bytes.NewReader(s.Raw))
		if e != nil || cfg.Width != *w || cfg.Height != *h || !scanNoSpecialJPEG(s.Raw) || (*cs == "DeviceGray" && cfg.ColorModel != color.GrayModel) || (*cs == "DeviceRGB" && cfg.ColorModel != color.YCbCrModel) {
			return nil, errors.New("JPEG 头、色彩状态或结束标记无法核实")
		}
	} else if filter == "raw" {
		channels := 3
		if *cs == "DeviceGray" {
			channels = 1
		}
		if int64(len(s.Raw)) != int64(*w)*int64(*h)*int64(channels) {
			return nil, errors.New("原始图像字节长度不符")
		}
	}
	hash := sha256.Sum256(s.Raw)
	return &scanImagePlan{ref: ref, entry: entry, stream: s, w: *w, h: *h, space: *cs, filter: filter, interpolate: interp, hash: hash, newHash: hash, newW: *w, newH: *h}, nil
}
func scanBox(r *types.Rectangle) [4]float64 { return [4]float64{r.LL.X, r.LL.Y, r.UR.X, r.UR.Y} }
func scanFinitePositive(f float64) bool     { return f > 0 && !math.IsNaN(f) && !math.IsInf(f, 0) }
func scanNearly(a, b, eps float64) bool {
	return !math.IsNaN(a) && !math.IsNaN(b) && !math.IsInf(a, 0) && !math.IsInf(b, 0) && math.Abs(a-b) <= eps
}

func scanPlan(data []byte, step func(string), cancelled func() bool) (*scanDocument, error) {
	if scanCancel(cancelled) {
		return nil, ErrScanCompressionCancelled
	}
	// Reuse fail-closed structural trailer guard (including direct,
	// historical and hybrid /Encrypt) before any content parsing.
	if e := checkDuplexEncryption(data); e != nil {
		return nil, fmt.Errorf("不能有损扫描压缩：%w", e)
	}
	conf := model.NewDefaultConfiguration()
	conf.Offline = true
	conf.Cmd = model.UPDATEIMAGES
	ctx, e := api.ReadContext(bytes.NewReader(data), conf)
	if e != nil {
		return nil, errors.New("PDF 无法打开（可能加密或损坏）；未改写原件")
	}
	if e = scanGuardContext(ctx); e != nil {
		return nil, e
	}
	if e = api.ValidateContext(ctx); e != nil {
		return nil, scanFallback("PDF 结构无法验证")
	}
	// Validation resolves additional cross-reference entries and signature
	// flags. Repeat the protected-document guard on the validated context.
	if e = scanGuardContext(ctx); e != nil {
		return nil, e
	}
	if ctx.PageCount < 1 || ctx.PageCount > scanCompressPageLimit {
		return nil, scanFallback("暂支持 1–200 页；较长扫描件可拆分副本")
	}
	w, e := localPDFWorker()
	if e != nil {
		return nil, errors.New("本机 PDF 验证组件不可用或暂忙，请重试")
	}
	defer w.Close()
	doc, e := w.OpenDocument(&requests.OpenDocument{File: &data})
	if e != nil {
		return nil, scanFallback("PDF 无法完整渲染打开")
	}
	defer w.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc.Document})
	count, e := w.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc.Document})
	if e != nil || count.PageCount != ctx.PageCount {
		return nil, scanFallback("两种 PDF 解析器无法确认一致页数")
	}
	sec, e := w.FPDF_GetSecurityHandlerRevision(&requests.FPDF_GetSecurityHandlerRevision{Document: doc.Document})
	if e != nil || sec.SecurityHandlerRevision != -1 {
		return nil, errors.New("PDF 安全保护无法核实；请保留原件，不进行有损压缩")
	}
	form, e := w.FPDF_GetFormType(&requests.FPDF_GetFormType{Document: doc.Document})
	sig, es := w.FPDF_GetSignatureCount(&requests.FPDF_GetSignatureCount{Document: doc.Document})
	att, ea := w.FPDFDoc_GetAttachmentCount(&requests.FPDFDoc_GetAttachmentCount{Document: doc.Document})
	if e != nil || es != nil || ea != nil || form.FormType != 0 || sig.Count != 0 || att.AttachmentCount != 0 {
		return nil, scanFallback("PDF 含签名、表单或附件，或其状态无法核实")
	}
	d := &scanDocument{ctx: ctx}
	images := map[types.IndirectRef]*scanImagePlan{}
	var totalPixels int64
	for i := 1; i <= ctx.PageCount; i++ {
		if scanCancel(cancelled) {
			return nil, ErrScanCompressionCancelled
		}
		if step != nil {
			step(fmt.Sprintf("核对第 %d / %d 扫描页", i, ctx.PageCount))
		}
		bad := func(reason string) (*scanDocument, error) {
			return nil, scanFallback(fmt.Sprintf("第 %d 页：%s", i, reason))
		}
		pageDict, _, attrs, e := ctx.PageDict(i, false)
		if e != nil || pageDict == nil || attrs == nil || attrs.MediaBox == nil {
			return bad("页面框无法核实")
		}
		vw, vh, _, e := numberGeometry(pageDict, attrs, ctx)
		if e != nil {
			return bad("非标准页面单位、页面尺寸或旋转方式")
		}
		for _, k := range []string{"AA", "AF", "Group", "Metadata", "PieceInfo", "StructParents", "Thumb", "Trans", "Dur", "PresSteps"} {
			if _, ok := pageDict.Find(k); ok {
				return bad("含额外页面功能或复杂图层")
			}
		}
		if ref, ok := pageDict.Find("Annots"); ok {
			list, e := ctx.DereferenceArray(ref)
			if e != nil || len(list) != 0 {
				return bad("含批注、表单或交互外观")
			}
		}
		content, rawHash, e := scanContent(ctx, i, pageDict)
		if e != nil {
			return bad(e.Error())
		}
		name, e := scanImageResourceName(content)
		if e != nil {
			return bad(e.Error())
		}
		if attrs.Resources == nil {
			return bad("缺少页面图像资源")
		}
		for k := range attrs.Resources {
			if k != "XObject" && k != "ProcSet" {
				return bad("含字体、复杂颜色或其他资源，不能确认纯扫描页")
			}
		}
		obj, ok := attrs.Resources.Find("XObject")
		if !ok {
			return bad("缺少直接图像资源")
		}
		res, e := ctx.DereferenceDict(obj)
		if e != nil || len(res) != 1 {
			return bad("不是唯一直接扫描图资源")
		}
		ref, ok := res[name].(types.IndirectRef)
		if !ok {
			return bad("图像资源引用无法核实")
		}
		im := images[ref]
		if im == nil {
			im, e = scanImageHeader(ctx, ref)
			if e != nil {
				return bad(e.Error())
			}
			totalPixels += int64(im.w) * int64(im.h)
			if totalPixels > scanCompressTotalPixels {
				return bad("整份扫描图像总源像素超安全预算，请拆分副本")
			}
			images[ref] = im
			d.images = append(d.images, im)
		}
		page := requests.Page{ByIndex: &requests.PageByIndex{Document: doc.Document, Index: i - 1}}
		sz, e := w.GetPageSize(&requests.GetPageSize{Page: page})
		if e != nil || !scanNearly(sz.Width, vw, .02) || !scanNearly(sz.Height, vh, .02) {
			return bad("渲染页尺寸与原始页框不一致")
		}
		ann, e := w.FPDFPage_GetAnnotCount(&requests.FPDFPage_GetAnnotCount{Page: page})
		if e != nil || ann.Count != 0 {
			return bad("含注释或无法核实静态外观")
		}
		n, e := w.FPDFPage_CountObjects(&requests.FPDFPage_CountObjects{Page: page})
		if e != nil || n.Count != 1 {
			return bad("渲染器未确认单个直接图像")
		}
		objRef, e := w.FPDFPage_GetObject(&requests.FPDFPage_GetObject{Page: page, Index: 0})
		if e != nil {
			return bad("图像对象无法读取")
		}
		kind, e := w.FPDFPageObj_GetType(&requests.FPDFPageObj_GetType{PageObject: objRef.PageObject})
		if e != nil || kind.Type != enums.FPDF_PAGEOBJ_IMAGE {
			return bad("页面存在原生文字或非图像对象")
		}
		active, e := w.FPDFPageObj_GetIsActive(&requests.FPDFPageObj_GetIsActive{PageObject: objRef.PageObject})
		transparent, et := w.FPDFPageObj_HasTransparency(&requests.FPDFPageObj_HasTransparency{PageObject: objRef.PageObject})
		if e != nil || et != nil || !active.Active || transparent.HasTransparency {
			return bad("图像透明或可见状态无法确认")
		}
		pixels, e := w.FPDFImageObj_GetImagePixelSize(&requests.FPDFImageObj_GetImagePixelSize{ImageObject: objRef.PageObject})
		if e != nil || pixels.Width != uint(im.w) || pixels.Height != uint(im.h) {
			return bad("原图实际像素与 PDF 声明不一致")
		}
		t, e := w.GetPageText(&requests.GetPageText{Page: page})
		if e != nil || strings.TrimSpace(strings.Trim(t.Text, "\x00")) != "" {
			return bad("存在可搜索文字层或文字状态无法确认")
		}
		mat, e := w.FPDFPageObj_GetMatrix(&requests.FPDFPageObj_GetMatrix{PageObject: objRef.PageObject})
		if e != nil {
			return bad("图像放置矩阵无法读取")
		}
		m := [6]float64{float64(mat.Matrix.A), float64(mat.Matrix.B), float64(mat.Matrix.C), float64(mat.Matrix.D), float64(mat.Matrix.E), float64(mat.Matrix.F)}
		dx, dy := math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3])
		if !(scanFinitePositive(dx) && scanFinitePositive(dy) && math.Abs(m[0]*m[2]+m[1]*m[3])/(dx*dy) < .00001 && ((math.Abs(m[1])/dx < .00001 && math.Abs(m[2])/dy < .00001) || (math.Abs(m[0])/dx < .00001 && math.Abs(m[3])/dy < .00001))) {
			return bad("图像倾斜、变形或放置轴不可靠")
		}
		bbox, e := w.FPDFPageObj_GetBounds(&requests.FPDFPageObj_GetBounds{PageObject: objRef.PageObject})
		if e != nil {
			return bad("图像覆盖范围无法读取")
		}
		box, e := w.FPDF_GetPageBoundingBox(&requests.FPDF_GetPageBoundingBox{Page: page})
		if e != nil {
			return bad("可见页框无法读取")
		}
		proof := scanPagePlan{media: scanBox(attrs.MediaBox), crop: scanBox(attrs.MediaBox), rotate: attrs.Rotate, matrix: m, content: sha256.Sum256(content), rawContent: rawHash, resource: name, image: im, axisX: dx, axisY: dy}
		if attrs.CropBox != nil {
			proof.crop = scanBox(attrs.CropBox)
		}
		visible := [4]float64{max(proof.media[0], proof.crop[0]), max(proof.media[1], proof.crop[1]), min(proof.media[2], proof.crop[2]), min(proof.media[3], proof.crop[3])}
		actual := [4]float64{float64(box.Rect.Left), float64(box.Rect.Bottom), float64(box.Rect.Right), float64(box.Rect.Top)}
		for j := range visible {
			if !scanNearly(visible[j], actual[j], .02) {
				return bad("裁切边界两种解析结果不一致")
			}
		}
		ow := min(actual[2], float64(bbox.Right)) - max(actual[0], float64(bbox.Left))
		oh := min(actual[3], float64(bbox.Top)) - max(actual[1], float64(bbox.Bottom))
		if !(ow >= .75*(actual[2]-actual[0]) && oh >= .75*(actual[3]-actual[1])) {
			return bad("图像未覆盖可见页主要区域，不能确认主扫描图")
		}
		rot, e := w.FPDFPage_GetRotation(&requests.FPDFPage_GetRotation{Page: page})
		if e != nil || int(rot.PageRotation)*90 != ((attrs.Rotate%360)+360)%360 {
			return bad("页面旋转两种解析结果不一致")
		}
		im.maxAxisX = max(im.maxAxisX, dx)
		im.maxAxisY = max(im.maxAxisY, dy)
		d.pages = append(d.pages, proof)
	}
	return d, nil
}

func scanDpiRange(d *scanDocument, after bool) (float64, float64) {
	lower, upper := math.Inf(1), 0.0
	for _, p := range d.pages {
		iw, ih := p.image.w, p.image.h
		if after {
			iw, ih = p.image.newW, p.image.newH
		}
		dpi := math.Min(72*float64(iw)/p.axisX, 72*float64(ih)/p.axisY)
		lower = min(lower, dpi)
		upper = max(upper, dpi)
	}
	return lower, upper
}
func InspectScanCompression(file File, step func(string), cancelled func() bool) (info ScanCompressionInfo, err error) {
	defer func() {
		if recover() != nil {
			info = ScanCompressionInfo{}
			err = scanFallback("无法安全核实该扫描 PDF")
		}
	}()
	b, version, e := scanReadSource(file)
	if e != nil {
		return info, e
	}
	d, e := scanPlan(b, step, cancelled)
	if e != nil {
		return info, e
	}
	if scanCancel(cancelled) {
		return info, ErrScanCompressionCancelled
	}
	low, high := scanDpiRange(d, false)
	return ScanCompressionInfo{Version: version, SourceBytes: int64(len(b)), Pages: len(d.pages), Images: len(d.images), MinDPI: low, MaxDPI: high}, nil
}

func scanDecodeImage(p *scanImagePlan) (image.Image, error) {
	if p.filter == "jpeg" {
		im, e := jpeg.Decode(bytes.NewReader(p.stream.Raw))
		if e != nil || im.Bounds().Dx() != p.w || im.Bounds().Dy() != p.h {
			return nil, errors.New("JPEG 无法完整解码")
		}
		return im, nil
	}
	channels := 3
	if p.space == "DeviceGray" {
		channels = 1
	}
	want := int64(p.w) * int64(p.h) * int64(channels)
	data, e := scanDecodeStream(p.stream, want, false)
	if e != nil || int64(len(data)) != want {
		return nil, errors.New("扫描图像完整解码长度不符")
	}
	if channels == 1 {
		return &image.Gray{Pix: data, Stride: p.w, Rect: image.Rect(0, 0, p.w, p.h)}, nil
	}
	im := rawRGB(data, p.w, p.h)
	if im == nil {
		return nil, errors.New("RGB 图像无法完整解码")
	}
	return im, nil
}
func scanRecompressImage(p *scanImagePlan, profile scanProfile, cancelled func() bool) error {
	if scanCancel(cancelled) {
		return ErrScanCompressionCancelled
	}
	src, e := scanDecodeImage(p)
	if e != nil {
		return e
	}
	if scanCancel(cancelled) {
		return ErrScanCompressionCancelled
	}
	// A resource can be used by several pages with distinct placements.
	// Choose the largest required scale across ALL uses, based on the
	// lower effective DPI, preserving the raw aspect ratio; never upscale.
	scale := math.Min(1, math.Max(float64(profile.DPI)*p.maxAxisX/72/float64(p.w), float64(profile.DPI)*p.maxAxisY/72/float64(p.h)))
	if !scanFinitePositive(scale) {
		return errors.New("无法确认目标图像尺度")
	}
	scale = min(1, max(scale, 64/float64(p.w), 64/float64(p.h)))
	nw, nh := min(p.w, max(1, int(math.Ceil(float64(p.w)*scale)))), min(p.h, max(1, int(math.Ceil(float64(p.h)*scale))))
	resized := src
	if nw != p.w || nh != p.h {
		if p.space == "DeviceGray" {
			dst := image.NewGray(image.Rect(0, 0, nw, nh))
			drawx.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), drawx.Src, nil)
			resized = dst
		} else {
			dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
			drawx.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), drawx.Src, nil)
			resized = dst
		}
	}
	if scanCancel(cancelled) {
		return ErrScanCompressionCancelled
	}
	var b bytes.Buffer
	if e = jpeg.Encode(&b, resized, &jpeg.Options{Quality: profile.Quality}); e != nil {
		return errors.New("重新编码扫描图片失败")
	}
	if scanCancel(cancelled) {
		return ErrScanCompressionCancelled
	}
	// Do not sacrifice image quality for negligible savings or a larger
	// stream. Leave the original image object untouched in that case.
	if len(p.stream.Raw)-b.Len() < max(1024, len(p.stream.Raw)/100) {
		return nil
	}
	candidate, e := model.CreateDCTImageObject(nil, b.Bytes(), nw, nh, 8, p.space)
	if e != nil {
		return e
	}
	candidate.Delete("Interpolate")
	if p.interpolate != nil {
		candidate.Insert("Interpolate", types.Boolean(*p.interpolate))
	}
	p.entry.Object = *candidate
	p.newW, p.newH, p.newHash, p.changed = nw, nh, sha256.Sum256(candidate.Raw), true
	return nil
}

func scanProofEqual(before, after *scanDocument) bool {
	if len(before.pages) != len(after.pages) {
		return false
	}
	for i, a := range before.pages {
		b := after.pages[i]
		if a.rotate != b.rotate || a.content != b.content || a.rawContent != b.rawContent || a.resource != b.resource || a.image.space != b.image.space || a.image.newW != b.image.w || a.image.newH != b.image.h || a.image.newHash != b.image.hash {
			return false
		}
		if (a.image.interpolate == nil) != (b.image.interpolate == nil) || (a.image.interpolate != nil && *a.image.interpolate != *b.image.interpolate) {
			return false
		}
		for j := range a.media {
			if !scanNearly(a.media[j], b.media[j], .00001) || !scanNearly(a.crop[j], b.crop[j], .00001) {
				return false
			}
		}
		for j := range a.matrix {
			if !scanNearly(a.matrix[j], b.matrix[j], .00001) {
				return false
			}
		}
	}
	return true
}

// Only publish a new, exclusively named file after successful independent
// structure/page/image readback and an actual smaller byte size. On any
// failure/cancel/no gain, retain only the source and no final product.
func CompressScanPDF(file File, version, quality, parent string, step func(string), cancelled func() bool) (out ScanCompressionResult, err error) {
	defer func() {
		if recover() != nil {
			out = ScanCompressionResult{}
			err = scanFallback("处理或校验失败，未发布文件")
		}
	}()
	profile, e := scanCompressionProfile(quality)
	if e != nil {
		return out, e
	}
	if len(version) != 64 {
		return out, errors.New("请先核对当前扫描 PDF")
	}
	data, key, e := scanReadSource(file)
	if e != nil {
		return out, e
	}
	if key != version {
		return out, errors.New("源文件内容或身份已改变，请重新打开核对；未压缩")
	}
	d, e := scanPlan(data, step, cancelled)
	if e != nil {
		return out, e
	}
	out.SourceBytes = int64(len(data))
	out.Pages = len(d.pages)
	out.BeforeMinDPI, out.BeforeMaxDPI = scanDpiRange(d, false)
	for i, p := range d.images {
		if step != nil {
			step(fmt.Sprintf("解码并压缩扫描图 %d / %d", i+1, len(d.images)))
		}
		if e = scanRecompressImage(p, profile, cancelled); e != nil {
			if errors.Is(e, ErrScanCompressionCancelled) {
				return ScanCompressionResult{}, e
			}
			return ScanCompressionResult{}, scanFallback(fmt.Sprintf("第 %d 幅扫描图无法完整处理：%s", i+1, e))
		}
		if p.changed {
			out.ChangedImages++
		}
	}
	if scanCancel(cancelled) {
		return ScanCompressionResult{}, ErrScanCompressionCancelled
	}
	if out.ChangedImages == 0 {
		out.AfterMinDPI, out.AfterMaxDPI = out.BeforeMinDPI, out.BeforeMaxDPI
		out.Message = "扫描图未获得实质性体积收益，未生成副本；原件不变"
		return out, nil
	}
	for _, p := range d.pages {
		if p.image.changed {
			out.ChangedPages++
		}
	}
	// A candidate is not a product until independently read back and
	// exclusively published. The temp is on the chosen destination volume.
	f, e := os.CreateTemp(parent, ".doctrans-scan-compress-*")
	if e != nil {
		return ScanCompressionResult{}, errors.New("无法创建临时结果，请检查保存目录")
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if scanCancel(cancelled) {
		return ScanCompressionResult{}, ErrScanCompressionCancelled
	}
	if step != nil {
		step("正在写入待核验的新 PDF…")
	}
	if e = api.Write(d.ctx, f, d.ctx.Conf); e != nil {
		return ScanCompressionResult{}, errors.New("生成 PDF 失败，未发布副本")
	}
	if e = f.Sync(); e != nil {
		return ScanCompressionResult{}, errors.New("无法完整保存临时结果")
	}
	if e = f.Close(); e != nil {
		return ScanCompressionResult{}, errors.New("无法完整关闭临时结果")
	}
	st, e := os.Stat(tmp)
	if e != nil || st.Size() <= 0 {
		return ScanCompressionResult{}, errors.New("无法核对候选文件体积")
	}
	if scanCancel(cancelled) {
		return ScanCompressionResult{}, ErrScanCompressionCancelled
	}
	out.MeasuredCandidate = true
	out.OutputBytes = st.Size()
	if st.Size() >= out.SourceBytes {
		out.Message = "临时 PDF 未比原件小，未保留任何副本"
		return out, nil
	}
	candidate, e := os.ReadFile(tmp)
	if e != nil || int64(len(candidate)) != st.Size() {
		return ScanCompressionResult{}, errors.New("无法完整读回待核验 PDF，未发布")
	}
	checked, e := scanPlan(candidate, step, cancelled)
	if e != nil || !scanProofEqual(d, checked) {
		if errors.Is(e, ErrScanCompressionCancelled) {
			return ScanCompressionResult{}, e
		}
		return ScanCompressionResult{}, errors.New("新 PDF 页面数、页框、旋转、原内容流或扫描图校验失败，未发布副本")
	}
	out.AfterMinDPI, out.AfterMaxDPI = scanDpiRange(checked, false)
	if scanCancel(cancelled) {
		return ScanCompressionResult{}, ErrScanCompressionCancelled
	}
	dir, e := os.MkdirTemp(parent, "DocTrans-")
	if e != nil {
		return ScanCompressionResult{}, errors.New("无法创建新结果文件夹")
	}
	kept := false
	defer func() {
		if !kept {
			os.Remove(dir)
		}
	}()
	if scanCancel(cancelled) {
		return ScanCompressionResult{}, ErrScanCompressionCancelled
	}
	const name = "scan-compressed.pdf"
	if e = publishNew(tmp, filepath.Join(dir, name)); e != nil {
		return ScanCompressionResult{}, errors.New("无法安全发布新副本；未覆盖任何文件")
	}
	kept = true
	out.Saved = true
	out.Dir = dir
	out.FileName = name
	out.Message = "扫描图像有损压缩副本已生成；原件不变，请核对清晰度与颜色"
	return out, nil
}
