"""Create independent synthetic four-page PDF/OFD and verify real UTF-8 TXT results."""
import zipfile, hashlib, tempfile, subprocess, sys, json, xml.etree.ElementTree as ET
from pathlib import Path
import fitz
from PIL import Image
from io import BytesIO

def fixture(directory):
    here=Path(directory);d=fitz.open()
    p=d.new_page(width=300,height=420)
    p.insert_text((30,50),"中文档案",fontname='china-s',fontsize=12)
    p.insert_text((30,80),"日本語",fontname='japan',fontsize=12)
    p.insert_text((30,110),"English 123",fontsize=12)
    d.new_page(width=240,height=320)
    p=d.new_page(width=230,height=260)
    raw=BytesIO();Image.new('RGB',(80,60),(160,180,200)).save(raw,format='PNG')
    image=raw.getvalue();p.insert_image(fitz.Rect(20,20,120,95),stream=image)
    p=d.new_page(width=280,height=340)
    p.insert_text((30,65),"INVISIBLE TEST",fontsize=12,render_mode=3)
    p.insert_text((30,100),"COVERED TEST",fontsize=12)
    p.draw_rect(fitz.Rect(27,85,145,106),color=(0,0,0),fill=(0,0,0))
    d.save(here/'fixture.pdf');d.close()
    ns='http://www.ofdspec.org/2016'
    with zipfile.ZipFile(here/'fixture.ofd','w',compression=zipfile.ZIP_DEFLATED) as z:
        z.writestr('OFD.xml',f'<OFD xmlns="{ns}" Version="1.0" DocType="OFD"><DocBody><DocRoot>Doc_0/Document.xml</DocRoot></DocBody></OFD>')
        z.writestr('Doc_0/Document.xml',f'<Document xmlns="{ns}"><CommonData><MaxUnitID>100</MaxUnitID><PageArea><PhysicalBox>0 0 210 297</PhysicalBox></PageArea><PublicRes>PublicRes.xml</PublicRes><DocumentRes>DocumentRes.xml</DocumentRes></CommonData><Pages>'+''.join(f'<Page ID="{i}" BaseLoc="Pages/P{i}/Content.xml"/>' for i in (1,2,3,4))+'</Pages></Document>')
        z.writestr('Doc_0/PublicRes.xml',f'<Res xmlns="{ns}" BaseLoc="Res"><Fonts><Font ID="20" FontName="SimSun"/></Fonts></Res>')
        z.writestr('Doc_0/DocumentRes.xml',f'<Res xmlns="{ns}" BaseLoc="Res"><DrawParams><DrawParam ID="30"><FillColor Value="0 0 0" Alpha="0"/></DrawParam></DrawParams><MultiMedias><MultiMedia ID="40" Type="Image" Format="PNG"><MediaFile>sample.png</MediaFile></MultiMedia></MultiMedias></Res>')
        z.writestr('Doc_0/Res/sample.png',image)
        for i in (1,2,3,4):
            rows=[]
            if i==1:
                rows=[f'<TextObject ID="{50+j}" Boundary="10 {10+j*8} 100 8" Font="20" Size="5"><TextCode X="0" Y="5">{s}</TextCode></TextObject>' for j,s in enumerate(("中文档案","日本語","English 123"))]
            if i==3:rows=['<ImageObject ID="60" ResourceID="40" Boundary="10 10 80 60" CTM="80 0 0 60 0 0"/>']
            if i==4:rows=['<TextObject ID="70" Boundary="10 10 100 8" Font="20" Size="5" DrawParam="30"><TextCode X="0" Y="5">INVISIBLE OFD</TextCode></TextObject>']
            z.writestr(f'Doc_0/Pages/P{i}/Content.xml',f'<Page xmlns="{ns}"><Content><Layer ID="{80+i}">' + ''.join(rows)+'</Layer></Content></Page>')

def digest(p):return hashlib.sha256(p.read_bytes()).hexdigest()
def normal(s):return ''.join(s.split())
def independent(source,output,page=0):
    b=output.read_bytes();result=b.decode('utf-8',errors='strict')
    parts=result.split('\f');wanted=[page] if page else [1,2,3,4]
    assert len(parts)==len(wanted),(len(parts),wanted,result[:1000])
    for n,part in zip(wanted,parts):assert f'=== 第 {n} 页 / 共 4 页（物理页序） ===' in part,part
    if source.suffix=='.pdf':
        text=subprocess.run(['pdftotext','-enc','UTF-8',str(source),'-'],check=True,capture_output=True).stdout.decode()
        actual=text.split('\f')
        for n,part in zip(wanted,parts):
            if n in (1,4):
                terms=('中文档案','日本語','English 123') if n==1 else ('INVISIBLE TEST','COVERED TEST')
                for term in terms:
                    assert normal(term) in normal(actual[n-1]),('Poppler input term',n,term,actual[n-1])
                    assert normal(term) in normal(part),('Go TXT term',n,term,part)
    else:
        with zipfile.ZipFile(source) as z:
            root=ET.fromstring(z.read('Doc_0/Document.xml'))
            pages=root.findall('.//{*}Pages/{*}Page');assert len(pages)==4
            for n,part in zip(wanted,parts):
                p=ET.fromstring(z.read('Doc_0/'+pages[n-1].attrib['BaseLoc']))
                text='\n'.join(t.text or '' for t in p.findall('.//{*}TextCode'))
                if n in (1,4):assert normal(text) in normal(part),(n,text,part)
    for n,part in zip(wanted,parts):
        if n==2:assert '[结构空白' in part,part
        if n==3:assert '[没有提取到文字层' in part,part
    print(f'PASS independent {"Poppler" if source.suffix==".pdf" else "OFD ZIP/XML"} → UTF-8 TXT; physical pages {wanted}, CJK/English and hidden text retained, blank/no-text distinguished, {len(parts)-1} page separators')

def main():
    mode=sys.argv[1]
    if mode=='generate':fixture(sys.argv[2]);return
    if mode=='verify':independent(Path(sys.argv[2]),Path(sys.argv[3]),int(sys.argv[4]) if len(sys.argv)>4 else 0);return
    exe=str(Path(sys.argv[2]).resolve())
    with tempfile.TemporaryDirectory(prefix='doctrans-text-independent-') as d:
        here=Path(d);fixture(here)
        for kind in ('PDF','OFD'):
            source=here/('fixture.'+kind.lower());sha=digest(source)
            def call(**args):
                r=json.loads(subprocess.run([exe,d],input=json.dumps(dict(Kind=kind,**args)),text=True,capture_output=True,check=True).stdout)
                if 'error' in r:raise RuntimeError(r["error"])
                return r['value']
            first=call(Op='read',Page=1);key=first['Version']
            statuses=[]
            for n in range(1,5):statuses.append(call(Op='read',Page=n,Version=key)['Status'])
            assert statuses==['text','blank','no-text','text'],(kind,statuses)
            for n in (0,4):
                r=call(Op='export',Page=n,Version=key);independent(source,Path(r['Dir'])/r['FileName'],n)
                assert digest(source)==sha
        print('PASS original input SHA256 unchanged for four independent products')
if __name__=='__main__':main()
