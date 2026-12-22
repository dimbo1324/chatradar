//! Decoding of the raw registry values behind Windows autostart.

/// `REG_SZ` / `REG_EXPAND_SZ` data: little-endian UTF-16, usually but not necessarily
/// NUL-terminated. Environment references are left as written.
pub(crate) fn registry_string(data: &[u8]) -> String {
    let units: Vec<u16> = data
        .chunks_exact(2)
        .map(|pair| u16::from_le_bytes([pair[0], pair[1]]))
        .take_while(|&unit| unit != 0)
        .collect();
    String::from_utf16_lossy(&units)
}

/// A value under `Explorer\StartupApproved`: the low bit of the first byte is set when
/// the entry is disabled (`02`/`06` enabled, `03`/`07` disabled). The bytes after it
/// hold the time of disabling.
pub(crate) fn startup_approved(data: &[u8]) -> Option<bool> {
    data.first().map(|flags| flags & 1 == 0)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn wide(text: &str) -> Vec<u8> {
        text.encode_utf16().flat_map(u16::to_le_bytes).collect()
    }

    #[test]
    fn strings_stop_at_the_terminator() {
        let command = r#""C:\Program Files\App\app.exe" --tray"#;
        assert_eq!(registry_string(&wide(command)), command);
        assert_eq!(registry_string(&wide("one\0two\0")), "one");
        assert_eq!(
            registry_string(&wide("%APPDATA%\\x.exe\0")),
            "%APPDATA%\\x.exe"
        );
        assert_eq!(registry_string(&wide("пуск 🚀\0")), "пуск 🚀");
    }

    #[test]
    fn malformed_string_data_does_not_panic() {
        assert_eq!(registry_string(&[]), "");
        assert_eq!(registry_string(&[0x41]), "");
        assert_eq!(registry_string(&[0x41, 0, 0x42]), "A");
        assert_eq!(registry_string(&[0x00, 0xD8]), "\u{FFFD}");
    }

    #[test]
    fn approval_flags_follow_the_low_bit() {
        let disabled = [3, 0, 0, 0, 0x10, 0x32, 0x54, 0x76, 0x98, 0xBA, 0xDC, 0x01];
        assert_eq!(startup_approved(&disabled), Some(false));
        assert_eq!(startup_approved(&[7]), Some(false));
        assert_eq!(startup_approved(&[2, 0, 0, 0]), Some(true));
        assert_eq!(startup_approved(&[6]), Some(true));
        assert_eq!(startup_approved(&[]), None);
    }
}
