"""Generate only synthetic PDFs and independently verify numbered outputs with PyMuPDF."""
import hashlib, json, math, sys, subprocess, tempfile
from pathlib import Path
import fitz

def make(target):
    d=fitz.open()
    for i,rotation in enumerate((0,90,180,270,0)):
        p=d.new_page(width=310+i*25,height=400-i*18)
        p.set_cropbox(fitz.Rect(18,16,p.rect.width-16,p.rect.height-20))
        if i!=4:
            p.insert_text((60,102),"KEEP TEXT "+chr(65+i),fontsize=12)
            p.insert_text((60,72),"档案记录",fontsize=10,fontname="china-s")
            p.draw_rect(fitz.Rect(50,120,116,158),color=(1,0,0),fill=(0.2,0.5,0.8))
            raster=b'P6\n2 2\n255\n'+bytes([255,0,0,0,255,0,0,0,255,255,255,0])
            p.insert_image(fitz.Rect(120,120,150,150),stream=raster)
            p.insert_link({"kind":fitz.LINK_URI,"uri":"https://example.invalid/unchanged","from":fitz.Rect(60,85,134,106)})
        p.set_rotation(rotation)
    d.set_toc([[1,"Start",1],[1,"Second section",3]])
    d[0].insert_link({"kind":fitz.LINK_GOTO,"page":2,"to":fitz.Point(48,72),"from":fitz.Rect(40,185,110,200)})
    for p in list(d)[:4]:
        _,r=d.xref_get_key(p.xref,"Resources")
        res=int(r.split()[0])
        font=p.get_fonts()[0][0]
        d.xref_set_key(res,"Font/DTPageNumber",f"{font} 0 R")
    d.save(target);d.close()

def sha(p):return hashlib.sha256(Path(p).read_bytes()).hexdigest()
def verify(src,output,position,first=2,last=5,start=17,size=12):
    d,got=fitz.open(src),fitz.open(output)
    assert len(d)==len(got)==5 and got.get_toc()==d.get_toc()
    for i in range(5):
        org,p=d[i],got[i]
        assert (p.rect,p.mediabox,p.cropbox,p.rotation)==(org.rect,org.mediabox,org.cropbox,org.rotation),(i,"page box or rotation changed")
        assert p.get_text().replace('\r','').startswith(org.get_text().replace('\r','')),(i,"original searchable text changed")
        links=lambda page:[(link.get('kind'),link.get('uri'),link.get('from'),link.get('page'),link.get('to')) for link in page.get_links()]
        assert links(p)==links(org),(i,"links changed",links(p),links(org))
        old=[d.xref_stream(k) for k in org.get_contents()]
        new=[got.xref_stream(k) for k in p.get_contents()]
        marked=first<=i+1<=last
        assert (new[1:-1] if marked else new)==old,(i,"old content streams changed")
        a,b=org.get_pixmap(alpha=False),p.get_pixmap(alpha=False)
        assert (a.width,a.height)==(b.width,b.height)
        # On visible page coordinates only the footer strip may gain pixels.
        stride=a.width*a.n
        if not marked:
            assert a.samples==b.samples and p.get_text()==org.get_text()
        else:
            assert a.samples[:(a.height-24-size-5)*stride]==b.samples[:(b.height-24-size-5)*stride],(i,"ink outside footer changed")
            assert a.samples!=b.samples,(i,"number is invisible")
            if i!=4:
                names={font[4] for font in p.get_fonts()}
                assert "DTPageNumber" in names and "DTPageNumber1" in names,(i,"existing resource name overwritten",names)
            num=str(start+i+1-first)
            spans=[s for block in p.get_text('dict')['blocks'] if 'lines' in block for line in block['lines'] for s in line['spans'] if s['text']==num]
            assert len(spans)==1,(i,num,p.get_text())
            span=spans[0]
            origin=fitz.Point(span['origin'])*p.rotation_matrix
            bounds=fitz.Rect(span['bbox'])*p.rotation_matrix
            assert abs(origin.y-(p.rect.height-24))<0.1,(i,"wrong baseline",origin,p.rect)
            edge=24 if position=="left" else p.rect.width-24 if position=="right" else p.rect.width/2
            actual=bounds.x0 if position=="left" else bounds.x1 if position=="right" else (bounds.x0+bounds.x1)/2
            assert abs(actual-edge)<0.2,(i,"wrong position",position,bounds,p.rect)
            assert abs(span['size']-size)<0.01,(i,"wrong font size")
            assert 0<=bounds.x0<bounds.x1<=p.rect.width and bounds.width>bounds.height*.5,(i,"clipped or vertical digit",bounds)
    print(f"PASS {position}: identical boxes, original stream bytes, original paint above footer, text, links and outlines; contiguous numbers {start}..{start+last-first} incl rotated and blank pages")
    d.close();got.close()

def main():
    if len(sys.argv)<3:raise SystemExit("usage: generate OUTPUT.pdf | verify SOURCE.pdf RESULT.pdf POS FIRST LAST START SIZE | e2e GO_DRIVER")
    mode=sys.argv[1]
    if mode=='generate':make(sys.argv[2]);return
    if mode=='verify':verify(sys.argv[2],sys.argv[3],sys.argv[4],*(int(x) for x in sys.argv[5:]));return
    exe=str(Path(sys.argv[2]).resolve())
    with tempfile.TemporaryDirectory(prefix="doctrans-page-no-check-") as tmp:
        source=Path(tmp)/'fixture.pdf';make(source)
        digest=sha(source)
        def call(**args):
            r=json.loads(subprocess.run([exe,tmp],input=json.dumps(args),text=True,capture_output=True,check=True).stdout)
            if 'error' in r:raise RuntimeError(r["error"])
            return r['value']
        info=call(Op='inspect');assert info['Pages']==5
        for pos in ("left","center","right"):
            result=call(Op='submit',Version=info['Version'],Opts=dict(First=2,Last=5,Start=17,FontSize=12,Position=pos))
            output=Path(result['Dir'])/result['FileName']
            assert result['Numbered']==4 and result['Pages']==5
            verify(source,output,pos)
            text=subprocess.run(["pdftotext","-layout",str(output),"-"],check=True,capture_output=True,text=True).stdout
            assert all(word in text for word in ("17","18","19","20","KEEP TEXT")),text
            assert sha(source)==digest
        print("PASS Poppler second reader and exact source hash; three distinct output directories")
if __name__=="__main__":main()
