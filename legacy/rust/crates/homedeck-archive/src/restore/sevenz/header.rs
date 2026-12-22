//! What has to be known about a `.7z` file *before* the decoder library touches it.
//!
//! `sevenz-rust2` decompresses a packed header while opening the archive, with no
//! memory ceiling, and exposes no way to set one. A few hundred bytes can declare a
//! dictionary of 4 GiB, and an allocation that size aborts the process. So the packed
//! header's own coder list is read here first, and every coder — the header's and the
//! content's — has to fit [`MAX_DICTIONARY_BYTES`].

use std::fs::File;
use std::io::{Read, Seek, SeekFrom};
use std::path::Path;

use crate::error::{ArchiveError, Result};

use super::super::staging::unreadable;

/// The largest LZMA/LZMA2 dictionary 7-Zip's own presets use ("ultra"); this build
/// writes 8 MiB.
pub(super) const MAX_DICTIONARY_BYTES: u64 = 256 * 1024 * 1024;
/// The header lists names and sizes only; 200 000 members fit in a fraction of this.
const MAX_HEADER_BYTES: u64 = 64 * 1024 * 1024;

const SIGNATURE: [u8; 6] = [b'7', b'z', 0xBC, 0xAF, 0x27, 0x1C];
const SIGNATURE_HEADER_BYTES: u64 = 32;

const ID_END: u8 = 0x00;
const ID_PACK_INFO: u8 = 0x06;
const ID_UNPACK_INFO: u8 = 0x07;
const ID_SIZE: u8 = 0x09;
const ID_CRC: u8 = 0x0A;
const ID_FOLDER: u8 = 0x0B;
const ID_CODERS_UNPACK_SIZE: u8 = 0x0C;
const ID_ENCODED_HEADER: u8 = 0x17;

const CODER_LZMA: &[u8] = &[0x03, 0x01, 0x01];
const CODER_LZMA2: &[u8] = &[0x21];
const CODER_AES: &[u8] = &[0x06, 0xF1, 0x07, 0x01];

const CODER_ID_LENGTH_MASK: u8 = 0x0F;
const CODER_IS_COMPLEX: u8 = 0x10;
const CODER_HAS_PROPERTIES: u8 = 0x20;
const LZMA_PROPERTY_BYTES: usize = 5;
const LZMA2_MAX_DICTIONARY_CODE: u8 = 40;

/// Refuses a file whose packed header would be unsafe to decompress.
pub(super) fn guard(archive: &Path) -> Result<()> {
    let read_error = |source| ArchiveError::Read {
        path: archive.to_path_buf(),
        source,
    };
    let mut file = File::open(archive).map_err(read_error)?;
    let length = file.metadata().map_err(read_error)?.len();

    let mut start = [0u8; SIGNATURE_HEADER_BYTES as usize];
    file.read_exact(&mut start)
        .map_err(|_| unreadable(archive, "too short to be a 7z archive"))?;
    if start[..SIGNATURE.len()] != SIGNATURE {
        return Err(unreadable(archive, "not a 7z archive"));
    }
    // An all-zero start header is what an interrupted writer leaves behind; the library
    // then guesses where the header is by scanning, which would skip this check.
    if start[8..].iter().all(|byte| *byte == 0) {
        return Err(unreadable(archive, "the archive was never finished"));
    }
    let offset = u64::from_le_bytes(array_at(&start, 12));
    let size = u64::from_le_bytes(array_at(&start, 20));
    let position = SIGNATURE_HEADER_BYTES
        .checked_add(offset)
        .filter(|position| position.checked_add(size).is_some_and(|end| end <= length))
        .ok_or_else(|| unreadable(archive, "the header lies outside the file"))?;
    if size > MAX_HEADER_BYTES {
        return Err(unreadable(archive, "the header is implausibly large"));
    }
    if size == 0 {
        return Ok(());
    }

    file.seek(SeekFrom::Start(position)).map_err(read_error)?;
    let mut header = Vec::new();
    file.take(size)
        .read_to_end(&mut header)
        .map_err(read_error)?;
    let mut cursor = Cursor {
        archive,
        bytes: &header,
    };
    if cursor.byte()? == ID_ENCODED_HEADER {
        check_packed_header(&mut cursor)?;
    }
    Ok(())
}

fn array_at(bytes: &[u8], offset: usize) -> [u8; 8] {
    let mut out = [0u8; 8];
    out.copy_from_slice(&bytes[offset..offset + 8]);
    out
}

/// Checks one coder of any folder: no encryption, and a bounded dictionary.
pub(super) fn check_coder(archive: &Path, id: &[u8], properties: &[u8]) -> Result<()> {
    if id == CODER_AES {
        return Err(ArchiveError::Encrypted {
            archive: archive.to_path_buf(),
        });
    }
    let dictionary = if id == CODER_LZMA2 {
        match properties.first() {
            Some(code) if *code < LZMA2_MAX_DICTIONARY_CODE => {
                u64::from(2 | (code & 1)) << (code / 2 + 11)
            }
            _ => u64::MAX,
        }
    } else if id == CODER_LZMA {
        match properties.get(1..LZMA_PROPERTY_BYTES) {
            Some(&[a, b, c, d]) => u64::from(u32::from_le_bytes([a, b, c, d])),
            _ => u64::MAX,
        }
    } else {
        0
    };
    if dictionary > MAX_DICTIONARY_BYTES {
        return Err(unreadable(
            archive,
            "a compression dictionary exceeds the 256 MiB this build allows",
        ));
    }
    Ok(())
}

/// Walks the streams description of a packed header, up to and including the declared
/// unpacked sizes.
fn check_packed_header(cursor: &mut Cursor<'_>) -> Result<()> {
    let mut id = cursor.byte()?;
    if id == ID_PACK_INFO {
        cursor.number()?;
        let streams = cursor.count()?;
        loop {
            match cursor.byte()? {
                ID_END => break,
                ID_SIZE => {
                    for _ in 0..streams {
                        cursor.number()?;
                    }
                }
                ID_CRC => cursor.skip_digests(streams)?,
                _ => return Err(cursor.malformed()),
            }
        }
        id = cursor.byte()?;
    }
    if id != ID_UNPACK_INFO || cursor.byte()? != ID_FOLDER {
        return Err(cursor.malformed());
    }
    let folders = cursor.count()?;
    if cursor.byte()? != 0 {
        return Err(cursor.malformed());
    }
    let mut output_streams = 0usize;
    for _ in 0..folders {
        output_streams = output_streams.saturating_add(check_folder(cursor)?);
    }
    if cursor.byte()? != ID_CODERS_UNPACK_SIZE {
        return Err(cursor.malformed());
    }
    for _ in 0..output_streams {
        if cursor.number()? > MAX_HEADER_BYTES {
            return Err(unreadable(
                cursor.archive,
                "the unpacked header is implausibly large",
            ));
        }
    }
    Ok(())
}

/// One folder's coder graph; returns its number of output streams.
fn check_folder(cursor: &mut Cursor<'_>) -> Result<usize> {
    let coders = cursor.count()?;
    let mut inputs = 0usize;
    let mut outputs = 0usize;
    for _ in 0..coders {
        let flags = cursor.byte()?;
        let id = cursor.take(usize::from(flags & CODER_ID_LENGTH_MASK))?;
        let (coder_inputs, coder_outputs) = if flags & CODER_IS_COMPLEX != 0 {
            (cursor.count()?, cursor.count()?)
        } else {
            (1, 1)
        };
        inputs = inputs.saturating_add(coder_inputs);
        outputs = outputs.saturating_add(coder_outputs);
        let properties = if flags & CODER_HAS_PROPERTIES != 0 {
            let length = cursor.count()?;
            cursor.take(length)?
        } else {
            &[]
        };
        check_coder(cursor.archive, id, properties)?;
    }
    let bind_pairs = outputs.checked_sub(1).ok_or_else(|| cursor.malformed())?;
    for _ in 0..bind_pairs {
        cursor.number()?;
        cursor.number()?;
    }
    let packed = inputs
        .checked_sub(bind_pairs)
        .ok_or_else(|| cursor.malformed())?;
    if packed > 1 {
        for _ in 0..packed {
            cursor.number()?;
        }
    }
    Ok(outputs)
}

struct Cursor<'a> {
    archive: &'a Path,
    bytes: &'a [u8],
}

impl<'a> Cursor<'a> {
    fn malformed(&self) -> ArchiveError {
        unreadable(self.archive, "the header is malformed")
    }

    fn take(&mut self, count: usize) -> Result<&'a [u8]> {
        let (head, tail) = self
            .bytes
            .split_at_checked(count)
            .ok_or_else(|| self.malformed())?;
        self.bytes = tail;
        Ok(head)
    }

    fn byte(&mut self) -> Result<u8> {
        Ok(self.take(1)?[0])
    }

    /// The 7z variable-length integer: leading one bits of the first byte count the
    /// little-endian bytes that follow.
    fn number(&mut self) -> Result<u64> {
        let first = u64::from(self.byte()?);
        let mut mask = 0x80u64;
        let mut value = 0u64;
        for index in 0..8 {
            if first & mask == 0 {
                return Ok(value | ((first & (mask - 1)) << (8 * index)));
            }
            value |= u64::from(self.byte()?) << (8 * index);
            mask >>= 1;
        }
        Ok(value)
    }

    /// A count of things that each occupy at least one byte further on.
    fn count(&mut self) -> Result<usize> {
        let value = self.number()?;
        usize::try_from(value)
            .ok()
            .filter(|count| *count <= self.bytes.len())
            .ok_or_else(|| self.malformed())
    }

    fn skip_digests(&mut self, count: usize) -> Result<()> {
        let defined = if self.byte()? != 0 {
            count
        } else {
            self.take(count.div_ceil(8))?
                .iter()
                .map(|byte| byte.count_ones() as usize)
                .sum()
        };
        self.take(defined.saturating_mul(4))?;
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn check(id: &[u8], properties: &[u8]) -> Result<()> {
        check_coder(Path::new("a.7z"), id, properties)
    }

    #[test]
    fn dictionaries_up_to_the_ceiling_pass_and_larger_ones_do_not() {
        // LZMA2 property 32 is 256 MiB, 33 is 384 MiB, 40 is "4 GiB".
        assert!(check(CODER_LZMA2, &[32]).is_ok());
        for code in [33, 40, 63] {
            assert!(check(CODER_LZMA2, &[code]).is_err(), "{code}");
        }
        let lzma = |dictionary: u32| {
            let mut properties = vec![0x5D];
            properties.extend_from_slice(&dictionary.to_le_bytes());
            check(CODER_LZMA, &properties)
        };
        assert!(lzma(8 * 1024 * 1024).is_ok());
        assert!(lzma(u32::MAX).is_err());
    }

    #[test]
    fn missing_properties_are_refused_rather_than_assumed_small() {
        assert!(check(CODER_LZMA2, &[]).is_err());
        assert!(check(CODER_LZMA, &[0x5D, 0]).is_err());
    }

    #[test]
    fn an_encrypting_coder_is_named_as_encryption() {
        let error = check(CODER_AES, &[]).unwrap_err();
        assert!(matches!(error, ArchiveError::Encrypted { .. }), "{error:?}");
    }

    fn guard_bytes(next_header: &[u8]) -> Result<()> {
        let mut bytes = SIGNATURE.to_vec();
        bytes.extend_from_slice(&[0, 4, 1, 0, 0, 0]);
        bytes.extend_from_slice(&0u64.to_le_bytes());
        bytes.extend_from_slice(&(next_header.len() as u64).to_le_bytes());
        bytes.extend_from_slice(&[0; 4]);
        bytes.extend_from_slice(next_header);
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("a.7z");
        std::fs::write(&path, bytes).unwrap();
        guard(&path)
    }

    /// A packed header asking for a 4 GiB dictionary, refused before any decoder exists.
    #[test]
    fn a_packed_header_with_a_huge_dictionary_is_refused() {
        let header = |dictionary_code: u8| {
            vec![
                ID_ENCODED_HEADER,
                ID_PACK_INFO,
                0,
                1,
                ID_SIZE,
                4,
                ID_END,
                ID_UNPACK_INFO,
                ID_FOLDER,
                1,
                0,
                1,
                CODER_HAS_PROPERTIES | 1,
                0x21,
                1,
                dictionary_code,
                ID_CODERS_UNPACK_SIZE,
                16,
                ID_END,
            ]
        };
        assert!(guard_bytes(&header(20)).is_ok());
        let error = guard_bytes(&header(40)).unwrap_err();
        assert!(error.to_string().contains("dictionary"), "{error}");
    }

    #[test]
    fn truncated_and_foreign_files_are_refused() {
        assert!(guard_bytes(&[ID_ENCODED_HEADER, ID_PACK_INFO]).is_err());
        let dir = tempfile::tempdir().unwrap();
        for (name, bytes) in [("empty.7z", vec![]), ("zeros.7z", vec![0u8; 64])] {
            let path = dir.path().join(name);
            std::fs::write(&path, bytes).unwrap();
            assert!(guard(&path).is_err(), "{name}");
        }
        let unfinished = dir.path().join("unfinished.7z");
        let mut bytes = SIGNATURE.to_vec();
        bytes.resize(64, 0);
        std::fs::write(&unfinished, bytes).unwrap();
        assert!(guard(&unfinished).is_err());
    }
}
