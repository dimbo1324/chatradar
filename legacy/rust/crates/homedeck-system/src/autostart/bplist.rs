//! The binary property list format (`bplist00`), as far as a launchd job needs it. Every
//! offset and length comes from the file, so every read is bounds-checked and the work
//! done is capped.

use super::plist::{MAX_DEPTH, Value};

pub(crate) const MAGIC: &[u8] = b"bplist00";

const TRAILER_BYTES: usize = 32;
const TRAILER_OFFSET_SIZE: usize = 6;
const TRAILER_REF_SIZE: usize = 7;
const TRAILER_OBJECT_COUNT: usize = 8;
const TRAILER_TOP_OBJECT: usize = 16;
const TRAILER_TABLE_OFFSET: usize = 24;
const MAX_INTEGER_BYTES: usize = 8;
/// Containers may share objects, so a small file can describe an enormous tree. These
/// bound the values and the string bytes built from one file.
const MAX_VALUES: u32 = 10_000;
const MAX_STRING_BYTES: usize = 4 * 1024 * 1024;
const LENGTH_FOLLOWS: u8 = 0x0F;

const KIND_SIMPLE: u8 = 0x0;
const KIND_INTEGER: u8 = 0x1;
const KIND_ASCII: u8 = 0x5;
const KIND_UTF16: u8 = 0x6;
const KIND_ARRAY: u8 = 0xA;
const KIND_DICTIONARY: u8 = 0xD;
const SIMPLE_FALSE: u8 = 0x8;
const SIMPLE_TRUE: u8 = 0x9;

struct Document<'a> {
    data: &'a [u8],
    offset_size: usize,
    ref_size: usize,
    object_count: usize,
    table_offset: usize,
    values_left: u32,
    string_bytes_left: usize,
}

fn big_endian(bytes: &[u8]) -> Option<usize> {
    if bytes.is_empty() || bytes.len() > MAX_INTEGER_BYTES {
        return None;
    }
    let value = bytes
        .iter()
        .fold(0u64, |value, &byte| (value << 8) | u64::from(byte));
    usize::try_from(value).ok()
}

pub(crate) fn parse(data: &[u8]) -> Option<Value> {
    if !data.starts_with(MAGIC) {
        return None;
    }
    let trailer = data.get(data.len().checked_sub(TRAILER_BYTES)?..)?;
    let field = |at: usize| big_endian(trailer.get(at..at + MAX_INTEGER_BYTES)?);
    let mut document = Document {
        data,
        offset_size: usize::from(*trailer.get(TRAILER_OFFSET_SIZE)?),
        ref_size: usize::from(*trailer.get(TRAILER_REF_SIZE)?),
        object_count: field(TRAILER_OBJECT_COUNT)?,
        table_offset: field(TRAILER_TABLE_OFFSET)?,
        values_left: MAX_VALUES,
        string_bytes_left: MAX_STRING_BYTES,
    };
    if document.offset_size == 0 || document.ref_size == 0 {
        return None;
    }
    document.object(field(TRAILER_TOP_OBJECT)?, 0)
}

impl<'a> Document<'a> {
    fn bytes(&self, at: usize, length: usize) -> Option<&'a [u8]> {
        self.data.get(at..at.checked_add(length)?)
    }

    fn offset_of(&self, index: usize) -> Option<usize> {
        if index >= self.object_count {
            return None;
        }
        let at = index
            .checked_mul(self.offset_size)?
            .checked_add(self.table_offset)?;
        big_endian(self.bytes(at, self.offset_size)?)
    }

    /// The element count of an object whose marker is at `at`, and where its body starts.
    fn length(&self, at: usize, nibble: u8) -> Option<(usize, usize)> {
        let after = at.checked_add(1)?;
        if nibble != LENGTH_FOLLOWS {
            return Some((usize::from(nibble), after));
        }
        let marker = *self.data.get(after)?;
        if marker >> 4 != KIND_INTEGER {
            return None;
        }
        let width = 1usize << (marker & 0x0F);
        let start = after.checked_add(1)?;
        let count = big_endian(self.bytes(start, width)?)?;
        Some((count, start.checked_add(width)?))
    }

    fn string_bytes(&mut self, start: usize, length: usize) -> Option<&'a [u8]> {
        self.string_bytes_left = self.string_bytes_left.checked_sub(length)?;
        self.bytes(start, length)
    }

    fn references(&self, start: usize, count: usize) -> Option<Vec<usize>> {
        let bytes = self.bytes(start, count.checked_mul(self.ref_size)?)?;
        if count > MAX_VALUES as usize {
            return None;
        }
        bytes.chunks_exact(self.ref_size).map(big_endian).collect()
    }

    fn object(&mut self, index: usize, depth: u32) -> Option<Value> {
        if depth > MAX_DEPTH {
            return None;
        }
        self.values_left = self.values_left.checked_sub(1)?;
        let at = self.offset_of(index)?;
        let marker = *self.data.get(at)?;
        let (kind, nibble) = (marker >> 4, marker & 0x0F);
        match kind {
            KIND_SIMPLE => Some(match nibble {
                SIMPLE_FALSE => Value::Boolean(false),
                SIMPLE_TRUE => Value::Boolean(true),
                _ => Value::Other,
            }),
            KIND_ASCII => {
                let (count, start) = self.length(at, nibble)?;
                let text = self.string_bytes(start, count)?;
                Some(Value::String(String::from_utf8_lossy(text).into_owned()))
            }
            KIND_UTF16 => {
                let (count, start) = self.length(at, nibble)?;
                let units: Vec<u16> = self
                    .string_bytes(start, count.checked_mul(2)?)?
                    .chunks_exact(2)
                    .map(|pair| u16::from_be_bytes([pair[0], pair[1]]))
                    .collect();
                Some(Value::String(String::from_utf16_lossy(&units)))
            }
            KIND_ARRAY => {
                let (count, start) = self.length(at, nibble)?;
                self.references(start, count)?
                    .into_iter()
                    .map(|item| self.object(item, depth + 1))
                    .collect::<Option<Vec<_>>>()
                    .map(Value::Array)
            }
            KIND_DICTIONARY => {
                let (count, start) = self.length(at, nibble)?;
                let keys = self.references(start, count)?;
                let values_start = start.checked_add(count.checked_mul(self.ref_size)?)?;
                let values = self.references(values_start, count)?;
                let mut pairs = Vec::with_capacity(keys.len());
                for (key, value) in keys.into_iter().zip(values) {
                    let Value::String(key) = self.object(key, depth + 1)? else {
                        return None;
                    };
                    pairs.push((key, self.object(value, depth + 1)?));
                }
                Some(Value::Dictionary(pairs))
            }
            _ => Some(Value::Other),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::super::plist::{LaunchJob, parse_job};
    use super::*;

    /// Assembles a file from raw objects, one byte per offset and reference.
    fn file(objects: &[Vec<u8>]) -> Vec<u8> {
        let mut data = MAGIC.to_vec();
        let mut offsets = Vec::new();
        for object in objects {
            offsets.push(u8::try_from(data.len()).unwrap());
            data.extend_from_slice(object);
        }
        let table = data.len() as u64;
        data.extend_from_slice(&offsets);
        data.extend_from_slice(&[0, 0, 0, 0, 0, 0, 1, 1]);
        data.extend_from_slice(&(objects.len() as u64).to_be_bytes());
        data.extend_from_slice(&0u64.to_be_bytes());
        data.extend_from_slice(&table.to_be_bytes());
        data
    }

    fn ascii(text: &str) -> Vec<u8> {
        let length = u8::try_from(text.len()).unwrap();
        let mut object = if length < LENGTH_FOLLOWS {
            vec![0x50 | length]
        } else {
            vec![0x5F, 0x10, length]
        };
        object.extend_from_slice(text.as_bytes());
        object
    }

    #[test]
    fn a_binary_job_reads_like_the_xml_one() {
        let utf16: Vec<u8> = std::iter::once(0x62)
            .chain("-é".encode_utf16().flat_map(u16::to_be_bytes))
            .collect();
        let data = file(&[
            vec![0xD3, 1, 2, 3, 4, 5, 6],
            ascii("Label"),
            ascii("ProgramArguments"),
            ascii("Disabled"),
            ascii("com.example.binary.job"),
            vec![0xA2, 7, 8],
            vec![0x09],
            ascii("/bin/tool"),
            utf16,
        ]);
        assert_eq!(
            parse_job(&data),
            Some(LaunchJob {
                label: Some("com.example.binary.job".to_owned()),
                command: "/bin/tool -é".to_owned(),
                disabled: true,
            })
        );
    }

    #[test]
    fn every_truncation_is_handled() {
        let data = file(&[vec![0xD1, 1, 2], ascii("Label"), ascii("x")]);
        assert!(parse(&data).is_some());
        for length in 0..data.len() {
            assert_eq!(parse(&data[..length]), None, "length {length}");
        }
    }

    #[test]
    fn corrupted_bytes_never_panic() {
        let data = file(&[vec![0xD1, 1, 2], ascii("Label"), vec![0xA1, 1]]);
        for position in 0..data.len() {
            for byte in [0x00, 0x0F, 0x1F, 0x5F, 0x6F, 0xAF, 0xDF, 0xFF] {
                let mut corrupt = data.clone();
                corrupt[position] = byte;
                let _ = parse(&corrupt);
            }
        }
    }

    #[test]
    fn self_references_and_fan_out_are_cut_off() {
        assert_eq!(parse(&file(&[vec![0xA1, 0]])), None);
        // Each level names the next one fourteen times: 14^8 values from a few bytes.
        let mut objects: Vec<Vec<u8>> = (1..=8u8)
            .map(|next| {
                let mut object = vec![0xAE];
                object.extend([next; 14]);
                object
            })
            .collect();
        objects.push(vec![0x09]);
        assert_eq!(parse(&file(&objects)), None);
    }

    #[test]
    fn a_non_string_key_or_foreign_magic_is_rejected() {
        assert_eq!(parse(&file(&[vec![0xD1, 1, 1], vec![0x09]])), None);
        assert_eq!(
            parse(b"bplist99 not this one at all, but long enough to try"),
            None
        );
    }
}
