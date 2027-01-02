'use strict';
// Read numeric ProductVersion from an x64 PE's RT_VERSION metadata. Never load
// or execute it; a full browser DLL may be hundreds of MB. This does not
// authenticate the publisher or certify that the runtime will launch.
// PE layout: https://learn.microsoft.com/windows/win32/debug/pe-format
// Version layout: https://learn.microsoft.com/windows/win32/menurc/vs-versioninfo
const fs = require('node:fs');
const key = Buffer.from('VS_VERSION_INFO\0', 'utf16le');

function productVersion(file) {
    const fd = fs.openSync(file, 'r');
    try {
        const size = fs.fstatSync(fd).size;
        const check = (ok, why) => { if (!ok) throw Error('invalid version metadata: ' + why); };
        let budget = 256 * 1024;
        const read = (offset, length) => {
            check(offset >= 0 && length >= 0 && offset + length <= size, 'truncated file');
            check(length <= budget, 'metadata exceeds inspection limit');
            budget -= length;
            const b = Buffer.alloc(length);
            for (let done = 0; done < length;) {
                const n = fs.readSync(fd, b, done, length - done, offset + done);
                check(n > 0, 'incomplete read');
                done += n;
            }
            return b;
        };
        const dos = read(0, 64);
        check(dos.readUInt16LE(0) === 0x5a4d, 'DOS header');
        const pe = dos.readUInt32LE(60), coff = read(pe, 24);
        check(coff.readUInt32LE(0) === 0x4550 && coff.readUInt16LE(4) === 0x8664, 'x64 PE header');
        const count = coff.readUInt16LE(6), optionalSize = coff.readUInt16LE(20);
        check(count > 0 && count <= 96 && optionalSize >= 136, 'section or optional header');
        const opt = read(pe + 24, 136);
        check(opt.readUInt16LE(0) === 0x20b && opt.readUInt32LE(108) >= 3, 'PE32+ data directories');
        const root = opt.readUInt32LE(128), span = opt.readUInt32LE(132);
        check(root !== 0 && span >= 16 && root + span <= 0x100000000, 'missing resource directory');

        const sections = read(pe + 24 + optionalSize, count * 40);
        function fileOffset(rva, length) {
            let found;
            for (let i = 0; i < sections.length; i += 40) {
                const delta = rva - sections.readUInt32LE(i + 12);
                const raw = sections.readUInt32LE(i + 16);
                const virtual = sections.readUInt32LE(i + 8);
                if (delta < 0 || delta + length > Math.min(virtual || raw, raw)) continue;
                check(found === undefined, 'ambiguous section');
                found = sections.readUInt32LE(i + 20) + delta;
            }
            check(found !== undefined && found + length <= size, 'resource outside section');
            return found;
        }
        function resource(offset, length) {
            check(offset >= 0 && offset + length <= span, 'resource-directory boundary');
            return read(fileOffset(root + offset, length), length);
        }
        function entries(offset) {
            const header = resource(offset, 16);
            const n = header.readUInt16LE(12) + header.readUInt16LE(14);
            check(n > 0 && n <= 4096, 'unsupported resource table size');
            const table = resource(offset + 16, 8 * n), result = [];
            for (let i = 0; i < table.length; i += 8)
                result.push({id: table.readUInt32LE(i), target: table.readUInt32LE(i + 4)});
            return result;
        }
        const children = ({target}) => {
            check(target >= 0x80000000, 'expected resource subdirectory');
            return entries(target - 0x80000000);
        };
        const types = entries(0).filter(e => e.id === 16); // RT_VERSION
        check(types.length === 1, 'missing or duplicate RT_VERSION');
        const values = new Set();
        for (const name of children(types[0])) {
            for (const {target} of children(name)) {
                check(target < 0x80000000, 'expected language data');
                const leaf = resource(target, 16);
                const rva = leaf.readUInt32LE(0), length = leaf.readUInt32LE(4);
                // Unlike directory offsets, a data leaf carries a full image RVA.
                check(length >= 92 && rva + length <= 0x100000000, 'version data range');
                const value = read(fileOffset(rva, length), 92);
                const declared = value.readUInt16LE(0);
                check(declared >= 92 && declared <= length && value.readUInt16LE(2) === 52 &&
                    value.readUInt16LE(4) === 0 && value.subarray(6, 6 + key.length).equals(key) &&
                    value.readUInt32LE(40) === 0xfeef04bd && value.readUInt32LE(44) === 0x10000,
                    'VS_FIXEDFILEINFO');
                // dwProductVersionMS and dwProductVersionLS, not FileVersion
                // nor the localized product version string.
                const ms = value.readUInt32LE(56), ls = value.readUInt32LE(60);
                values.add([ms >>> 16, ms & 0xffff, ls >>> 16, ls & 0xffff].join('.'));
                check(values.size === 1, 'conflicting product versions');
            }
        }
        check(values.size === 1, 'no fixed product version');
        return [...values][0];
    } finally {
        fs.closeSync(fd);
    }
}
module.exports = {productVersion};
