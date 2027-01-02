'use strict';
// Data-only x64 PE layout for reading RT_VERSION; contains no executable code.
// The CLI never launches a supplied component.
module.exports = function versionedPE(product = [120,0,0,0], secondLanguage, file = [1,0,0,0]) {
    const bytes = Buffer.alloc(1536), base = 512, rva = 0x1000;
    const u16 = (o,n)=>bytes.writeUInt16LE(n,o);
    const u32 = (o,n)=>bytes.writeUInt32LE(n,o);
    const pe = 64, opt = pe+24, sec = opt+240;
    bytes.write('MZ');u32(60,pe);bytes.write('PE\0\0',pe);u16(pe+4,0x8664);u16(pe+6,1);u16(pe+20,240);
    u16(opt,0x20b);u32(opt+108,16);u32(opt+128,rva);u32(opt+132,1024);
    bytes.write('.rsrc',sec);u32(sec+8,1024);u32(sec+12,rva);u32(sec+16,1024);u32(sec+20,base);
    function dir(at, entries) {
        u16(base+at+14,entries.length);
        entries.forEach(([id,target],i)=>{u32(base+at+16+8*i,id);u32(base+at+20+8*i,target);});
    }
    dir(0,[[16,0x80000020]]);dir(32,[[1,0x80000040]]);
    dir(64,secondLanguage ? [[1033,128],[2052,144]] : [[1033,128]]);
    for (const [i,ver] of (secondLanguage?[product,secondLanguage]:[product]).entries()) {
        const body=256+128*i, at=base+body, leaf=base+128+16*i;
        u32(leaf,rva+body);u32(leaf+4,92);
        u16(at,92);u16(at+2,52);bytes.write('VS_VERSION_INFO\0',at+6,32,'utf16le');
        u32(at+40,0xfeef04bd);u32(at+44,65536);
        const pair = (v,j)=>v[j]*65536+v[j+1];
        u32(at+48,pair(file,0));u32(at+52,pair(file,2));
        u32(at+56,pair(ver,0));u32(at+60,pair(ver,2));
    }
    return bytes;
};
