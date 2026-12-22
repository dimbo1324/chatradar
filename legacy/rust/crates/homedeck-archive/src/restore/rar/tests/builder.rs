//! A minimal RAR 5 writer (stored, uncompressed members) for building archives no
//! well-behaved tool would produce.

use std::fs;
use std::path::{Path, PathBuf};

pub(super) const SIGNATURE: &[u8] = b"Rar!\x1a\x07\x01\x00";

pub(super) const BLOCK_SERVICE: u64 = 3;
pub(super) const BLOCK_ENCRYPTION: u64 = 4;

pub(super) fn vint(mut value: u64) -> Vec<u8> {
    let mut bytes = Vec::new();
    loop {
        let byte = (value & 0x7F) as u8;
        value >>= 7;
        if value == 0 {
            bytes.push(byte);
            return bytes;
        }
        bytes.push(byte | 0x80);
    }
}

fn block(kind: u64, flags: u64, body: &[u8], extra: &[u8], data: &[u8]) -> Vec<u8> {
    let mut flags = flags;
    if !extra.is_empty() {
        flags |= 0x0001;
    }
    if !data.is_empty() {
        flags |= 0x0002;
    }
    let mut header = vint(kind);
    header.extend(vint(flags));
    if !extra.is_empty() {
        header.extend(vint(extra.len() as u64));
    }
    if !data.is_empty() {
        header.extend(vint(data.len() as u64));
    }
    header.extend_from_slice(body);
    header.extend_from_slice(extra);

    let mut sized = vint(header.len() as u64);
    sized.extend(header);
    let mut out = crc32fast::hash(&sized).to_le_bytes().to_vec();
    out.extend(sized);
    out.extend_from_slice(data);
    out
}

pub(super) fn extra_record(kind: u64, content: &[u8]) -> Vec<u8> {
    let mut record = vint(kind);
    record.extend_from_slice(content);
    let mut out = vint(record.len() as u64);
    out.extend(record);
    out
}

/// One file or service entry; every field a hostile archive might lie in is open.
#[derive(Clone)]
pub(super) struct Entry {
    pub(super) kind: u64,
    pub(super) name: Vec<u8>,
    pub(super) data: Vec<u8>,
    pub(super) block_flags: u64,
    pub(super) file_flags: u64,
    pub(super) declared_size: u64,
    pub(super) crc32: u32,
    pub(super) attributes: u64,
    pub(super) host: u64,
    pub(super) extra: Vec<u8>,
}

pub(super) fn file(name: &str, data: &[u8]) -> Entry {
    Entry {
        kind: 2,
        name: name.as_bytes().to_vec(),
        data: data.to_vec(),
        block_flags: 0,
        file_flags: 0x0004,
        declared_size: data.len() as u64,
        crc32: crc32fast::hash(data),
        attributes: 0x20,
        host: 0,
        extra: Vec::new(),
    }
}

pub(super) fn directory(name: &str) -> Entry {
    Entry {
        file_flags: 0x0001,
        attributes: 0x10,
        ..file(name, b"")
    }
}

impl Entry {
    fn encode(&self) -> Vec<u8> {
        let mut body = vint(self.file_flags);
        body.extend(vint(self.declared_size));
        body.extend(vint(self.attributes));
        if self.file_flags & 0x0004 != 0 {
            body.extend_from_slice(&self.crc32.to_le_bytes());
        }
        // Compression info: version 0, method 0 (stored).
        body.extend(vint(0));
        body.extend(vint(self.host));
        body.extend(vint(self.name.len() as u64));
        body.extend_from_slice(&self.name);
        block(self.kind, self.block_flags, &body, &self.extra, &self.data)
    }
}

pub(super) fn raw_block(kind: u64, flags: u64, body: &[u8]) -> Vec<u8> {
    block(kind, flags, body, &[], &[])
}

pub(super) fn archive_bytes(main_flags: u64, entries: &[Entry]) -> Vec<u8> {
    let mut bytes = SIGNATURE.to_vec();
    bytes.extend(raw_block(1, 0, &vint(main_flags)));
    for entry in entries {
        bytes.extend(entry.encode());
    }
    bytes.extend(raw_block(5, 0, &vint(0)));
    bytes
}

pub(super) fn write(dir: &Path, bytes: &[u8]) -> PathBuf {
    let path = dir.join("bundle.rar");
    fs::write(&path, bytes).unwrap();
    path
}

pub(super) fn archive_of(dir: &Path, entries: &[Entry]) -> PathBuf {
    write(dir, &archive_bytes(0, entries))
}
