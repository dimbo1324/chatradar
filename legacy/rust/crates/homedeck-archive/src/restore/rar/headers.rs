//! The RAR 5 block headers, read directly so that every member can be judged before
//! any tool is started. The tool's own listing is localised and drops what matters
//! here; the format (RARLAB's "RAR 5.0 archive format" note) is not.

use std::fs::File;
use std::io::{BufReader, Read, Seek, SeekFrom};
use std::path::Path;

use crate::error::{ArchiveError, Result};

use super::super::limits::ExtractLimits;
use super::super::members::{Member, MemberKind, forbidden};
use super::super::staging::unreadable;

const SIGNATURE_RAR5: [u8; 8] = [b'R', b'a', b'r', b'!', 0x1A, 0x07, 0x01, 0x00];
const SIGNATURE_RAR4: [u8; 7] = [b'R', b'a', b'r', b'!', 0x1A, 0x07, 0x00];

/// The format caps a header at 2 MiB: its size is at most three vint bytes.
const MAX_SIZE_FIELD_BYTES: usize = 3;
const MAX_VINT_BYTES: usize = 10;

const BLOCK_MAIN: u64 = 1;
const BLOCK_FILE: u64 = 2;
const BLOCK_SERVICE: u64 = 3;
const BLOCK_ENCRYPTION: u64 = 4;
const BLOCK_END: u64 = 5;

const FLAG_EXTRA_AREA: u64 = 0x0001;
const FLAG_DATA_AREA: u64 = 0x0002;
const FLAG_SKIP_IF_UNKNOWN: u64 = 0x0004;
const FLAG_SPLIT_BEFORE_OR_AFTER: u64 = 0x0008 | 0x0010;

const ARCHIVE_IS_VOLUME: u64 = 0x0001;
const END_MORE_VOLUMES: u64 = 0x0001;

const FILE_IS_DIRECTORY: u64 = 0x0001;
const FILE_HAS_MTIME: u64 = 0x0002;
const FILE_HAS_CRC: u64 = 0x0004;
const FILE_SIZE_UNKNOWN: u64 = 0x0008;

const EXTRA_ENCRYPTION: u64 = 0x01;
const EXTRA_VERSION: u64 = 0x04;
const EXTRA_REDIRECTION: u64 = 0x05;

const HOST_UNIX: u64 = 1;
const ATTRIBUTE_REPARSE_POINT: u64 = 0x400;
const UNIX_TYPE_MASK: u64 = 0o170_000;
const UNIX_TYPE_REGULAR: u64 = 0o100_000;
const UNIX_TYPE_DIRECTORY: u64 = 0o040_000;

/// Service blocks that describe the archive itself. Anything else (an NTFS stream, an
/// ACL) changes what extraction would create, and is refused.
const HARMLESS_SERVICES: [&[u8]; 3] = [b"CMT", b"QO", b"RR"];

/// One file or folder entry, with the checksum its content must have.
#[derive(Debug, Clone)]
pub(super) struct RarEntry {
    pub(super) member: Member,
    pub(super) crc32: Option<u32>,
}

/// Every entry of the archive, in the order its data is stored.
pub(super) fn read_entries(archive: &Path, limits: ExtractLimits) -> Result<Vec<RarEntry>> {
    let read_error = |source| ArchiveError::Read {
        path: archive.to_path_buf(),
        source,
    };
    let file = File::open(archive).map_err(read_error)?;
    let length = file.metadata().map_err(read_error)?.len();
    let mut reader = BufReader::new(file);

    let mut signature = [0u8; SIGNATURE_RAR5.len()];
    reader
        .read_exact(&mut signature)
        .map_err(|_| unreadable(archive, "too short to be a RAR archive"))?;
    if signature.starts_with(&SIGNATURE_RAR4) {
        return Err(unreadable(
            archive,
            "it uses the RAR 4 format; homedeck writes and reads RAR 5",
        ));
    }
    if signature != SIGNATURE_RAR5 {
        return Err(unreadable(archive, "not a RAR archive"));
    }

    let mut entries = Vec::new();
    loop {
        let header = read_header(archive, &mut reader)?;
        let mut cursor = Cursor {
            archive,
            bytes: &header,
        };
        let kind = cursor.vint()?;
        let flags = cursor.vint()?;
        let extra_size = if flags & FLAG_EXTRA_AREA != 0 {
            cursor.length()?
        } else {
            0
        };
        let data_size = if flags & FLAG_DATA_AREA != 0 {
            cursor.vint()?
        } else {
            0
        };
        let body_size = cursor
            .bytes
            .len()
            .checked_sub(extra_size)
            .ok_or_else(|| cursor.malformed())?;
        let mut body = Cursor {
            archive,
            bytes: &cursor.bytes[..body_size],
        };
        let extra = &cursor.bytes[body_size..];
        if flags & FLAG_SPLIT_BEFORE_OR_AFTER != 0 {
            return Err(unreadable(archive, "multi-volume archives are not read"));
        }

        match kind {
            BLOCK_MAIN => {
                if body.vint()? & ARCHIVE_IS_VOLUME != 0 {
                    return Err(unreadable(archive, "multi-volume archives are not read"));
                }
            }
            BLOCK_FILE => {
                if entries.len() >= limits.max_entries {
                    return Err(ExtractLimits::exceeded(
                        archive,
                        "member-count",
                        limits.max_entries.to_string(),
                    ));
                }
                entries.push(file_entry(&mut body, extra)?);
            }
            BLOCK_SERVICE => check_service(&mut body, extra)?,
            BLOCK_ENCRYPTION => {
                return Err(ArchiveError::Encrypted {
                    archive: archive.to_path_buf(),
                });
            }
            BLOCK_END => {
                if body.vint()? & END_MORE_VOLUMES != 0 {
                    return Err(unreadable(archive, "multi-volume archives are not read"));
                }
                return Ok(entries);
            }
            _ if flags & FLAG_SKIP_IF_UNKNOWN != 0 => {}
            _ => return Err(unreadable(archive, "it contains an unknown block")),
        }

        let position = reader.stream_position().map_err(read_error)?;
        let next = position
            .checked_add(data_size)
            .filter(|next| *next <= length)
            .ok_or_else(|| unreadable(archive, "the archive is truncated"))?;
        reader.seek(SeekFrom::Start(next)).map_err(read_error)?;
    }
}

/// Reads one block header and verifies its checksum, returning what follows the size.
fn read_header(archive: &Path, reader: &mut impl Read) -> Result<Vec<u8>> {
    let truncated = || unreadable(archive, "the archive is truncated");
    let mut checksum = [0u8; 4];
    reader.read_exact(&mut checksum).map_err(|_| truncated())?;

    let mut size_field = Vec::with_capacity(MAX_SIZE_FIELD_BYTES);
    let mut size = 0usize;
    loop {
        let mut byte = [0u8; 1];
        reader.read_exact(&mut byte).map_err(|_| truncated())?;
        size |= usize::from(byte[0] & 0x7F) << (7 * size_field.len());
        size_field.push(byte[0]);
        if byte[0] & 0x80 == 0 {
            break;
        }
        if size_field.len() == MAX_SIZE_FIELD_BYTES {
            return Err(unreadable(archive, "a block header is implausibly large"));
        }
    }

    let mut header = vec![0u8; size];
    reader.read_exact(&mut header).map_err(|_| truncated())?;
    let mut hasher = crc32fast::Hasher::new();
    hasher.update(&size_field);
    hasher.update(&header);
    if hasher.finalize() != u32::from_le_bytes(checksum) {
        return Err(unreadable(archive, "a block header is corrupt"));
    }
    Ok(header)
}

/// The fields a file block and a service block share.
struct FileFields<'a> {
    flags: u64,
    unpacked_size: u64,
    attributes: u64,
    crc32: Option<u32>,
    host: u64,
    name: &'a [u8],
}

fn file_fields<'a>(body: &mut Cursor<'a>) -> Result<FileFields<'a>> {
    let flags = body.vint()?;
    let unpacked_size = body.vint()?;
    let attributes = body.vint()?;
    if flags & FILE_HAS_MTIME != 0 {
        body.u32()?;
    }
    let crc32 = if flags & FILE_HAS_CRC != 0 {
        Some(body.u32()?)
    } else {
        None
    };
    body.vint()?;
    let host = body.vint()?;
    let name_length = body.length()?;
    let name = body.take(name_length)?;
    Ok(FileFields {
        flags,
        unpacked_size,
        attributes,
        crc32,
        host,
        name,
    })
}

fn file_entry(body: &mut Cursor<'_>, extra: &[u8]) -> Result<RarEntry> {
    let archive = body.archive;
    let fields = file_fields(body)?;
    let name = std::str::from_utf8(fields.name)
        .map_err(|_| unreadable(archive, "a member name is not valid UTF-8"))?
        .to_string();

    for record in extra_records(archive, extra)? {
        match record {
            EXTRA_ENCRYPTION => {
                return Err(ArchiveError::Encrypted {
                    archive: archive.to_path_buf(),
                });
            }
            EXTRA_REDIRECTION => {
                return Err(forbidden(
                    &name,
                    "it is a symbolic link, hard link, junction or file reference",
                ));
            }
            EXTRA_VERSION => return Err(forbidden(&name, "it is an old version of a file")),
            _ => {}
        }
    }
    if fields.flags & FILE_SIZE_UNKNOWN != 0 {
        return Err(forbidden(&name, "its size is not declared"));
    }

    let is_directory = fields.flags & FILE_IS_DIRECTORY != 0;
    let unix_mode = if fields.host == HOST_UNIX {
        let kind = fields.attributes & UNIX_TYPE_MASK;
        if !matches!(kind, 0 | UNIX_TYPE_REGULAR | UNIX_TYPE_DIRECTORY) {
            return Err(forbidden(&name, "it is a link or a special file"));
        }
        u32::try_from(fields.attributes).ok()
    } else {
        if fields.attributes & ATTRIBUTE_REPARSE_POINT != 0 {
            return Err(forbidden(&name, "it is a link or a special file"));
        }
        None
    };

    Ok(RarEntry {
        member: Member {
            name,
            kind: if is_directory {
                MemberKind::Directory
            } else {
                MemberKind::File
            },
            size: if is_directory {
                0
            } else {
                fields.unpacked_size
            },
            unix_mode,
        },
        crc32: fields.crc32,
    })
}

fn check_service(body: &mut Cursor<'_>, extra: &[u8]) -> Result<()> {
    let archive = body.archive;
    let fields = file_fields(body)?;
    if extra_records(archive, extra)?.contains(&EXTRA_ENCRYPTION) {
        return Err(ArchiveError::Encrypted {
            archive: archive.to_path_buf(),
        });
    }
    if HARMLESS_SERVICES.contains(&fields.name) {
        return Ok(());
    }
    Err(forbidden(
        &String::from_utf8_lossy(fields.name),
        "it attaches a stream or permissions to a file",
    ))
}

/// The record types present in a header's extra area.
fn extra_records(archive: &Path, extra: &[u8]) -> Result<Vec<u64>> {
    let mut cursor = Cursor {
        archive,
        bytes: extra,
    };
    let mut types = Vec::new();
    while !cursor.bytes.is_empty() {
        let size = cursor.length()?;
        let mut record = Cursor {
            archive,
            bytes: cursor.take(size)?,
        };
        types.push(record.vint()?);
    }
    Ok(types)
}

struct Cursor<'a> {
    archive: &'a Path,
    bytes: &'a [u8],
}

impl<'a> Cursor<'a> {
    fn malformed(&self) -> ArchiveError {
        unreadable(self.archive, "a block header is malformed")
    }

    fn take(&mut self, count: usize) -> Result<&'a [u8]> {
        let (head, tail) = self
            .bytes
            .split_at_checked(count)
            .ok_or_else(|| self.malformed())?;
        self.bytes = tail;
        Ok(head)
    }

    fn u32(&mut self) -> Result<u32> {
        let bytes = self.take(4)?;
        Ok(u32::from_le_bytes([bytes[0], bytes[1], bytes[2], bytes[3]]))
    }

    /// Seven bits per byte, least significant first, the high bit marking continuation.
    fn vint(&mut self) -> Result<u64> {
        let mut value = 0u64;
        for index in 0..MAX_VINT_BYTES {
            let byte = self.take(1)?[0];
            let bits = u64::from(byte & 0x7F);
            let shifted = bits << (7 * index);
            if shifted >> (7 * index) != bits {
                return Err(self.malformed());
            }
            value |= shifted;
            if byte & 0x80 == 0 {
                return Ok(value);
            }
        }
        Err(self.malformed())
    }

    /// A vint that measures something inside this header.
    fn length(&mut self) -> Result<usize> {
        let value = self.vint()?;
        usize::try_from(value)
            .ok()
            .filter(|length| *length <= self.bytes.len())
            .ok_or_else(|| self.malformed())
    }
}
