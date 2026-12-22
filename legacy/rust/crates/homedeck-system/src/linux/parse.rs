//! Pure parsers for the `/proc` text formats, compiled on every OS so the fixtures run
//! everywhere.

use std::net::{IpAddr, Ipv4Addr, Ipv6Addr};

use crate::join::RawSocket;
use crate::model::{
    Protocol, STATE_CLOSE_WAIT, STATE_CLOSED, STATE_CLOSING, STATE_ESTABLISHED, STATE_FIN_WAIT_1,
    STATE_FIN_WAIT_2, STATE_LAST_ACK, STATE_LISTEN, STATE_SYN_RECEIVED, STATE_SYN_SENT,
    STATE_TIME_WAIT,
};

const HEX_RADIX: u32 = 16;
const IPV4_HEX_LEN: usize = 8;
const IPV6_HEX_LEN: usize = 32;
const WORD_HEX_LEN: usize = 8;
const SOCKET_LINK_PREFIX: &str = "socket:[";
const SOCKET_LINK_SUFFIX: &str = "]";

const NET_LOCAL_FIELD: usize = 1;
const NET_REMOTE_FIELD: usize = 2;
const NET_STATE_FIELD: usize = 3;
const NET_INODE_FIELD: usize = 9;

pub(crate) fn parse_socket_inode(link: &str) -> Option<u64> {
    link.strip_prefix(SOCKET_LINK_PREFIX)?
        .strip_suffix(SOCKET_LINK_SUFFIX)?
        .parse()
        .ok()
}

/// Each 32-bit word is printed by the kernel as a native-endian integer, so the bytes
/// are recovered with `to_ne_bytes` — little-endian on every platform this ships on.
pub(crate) fn parse_hex_address(hex: &str) -> Option<IpAddr> {
    match hex.len() {
        IPV4_HEX_LEN => {
            let word = u32::from_str_radix(hex, HEX_RADIX).ok()?;
            Some(IpAddr::V4(Ipv4Addr::from(word.to_ne_bytes())))
        }
        IPV6_HEX_LEN => {
            let mut bytes = [0u8; 16];
            for (index, chunk) in bytes.chunks_exact_mut(4).enumerate() {
                let start = index * WORD_HEX_LEN;
                let part = hex.get(start..start + WORD_HEX_LEN)?;
                let word = u32::from_str_radix(part, HEX_RADIX).ok()?;
                chunk.copy_from_slice(&word.to_ne_bytes());
            }
            Some(IpAddr::V6(Ipv6Addr::from(bytes)))
        }
        _ => None,
    }
}

pub(crate) fn parse_endpoint(text: &str) -> Option<(IpAddr, u16)> {
    let (address, port) = text.split_once(':')?;
    let address = parse_hex_address(address)?;
    let port = u16::from_str_radix(port, HEX_RADIX).ok()?;
    Some((address, port))
}

/// `include/net/tcp_states.h`; `NEW_SYN_RECV` (0x0C) is a half-open request socket and
/// is reported as the SYN_RECEIVED it is from the outside.
pub(crate) fn tcp_state_name(code: u8) -> Option<&'static str> {
    match code {
        0x01 => Some(STATE_ESTABLISHED),
        0x02 => Some(STATE_SYN_SENT),
        0x03 | 0x0C => Some(STATE_SYN_RECEIVED),
        0x04 => Some(STATE_FIN_WAIT_1),
        0x05 => Some(STATE_FIN_WAIT_2),
        0x06 => Some(STATE_TIME_WAIT),
        0x07 => Some(STATE_CLOSED),
        0x08 => Some(STATE_CLOSE_WAIT),
        0x09 => Some(STATE_LAST_ACK),
        0x0A => Some(STATE_LISTEN),
        0x0B => Some(STATE_CLOSING),
        _ => None,
    }
}

/// One `/proc/net/{tcp,tcp6,udp,udp6}` table: the header line and malformed rows are
/// skipped. The pid is left empty; the caller resolves it from the socket inode.
pub(crate) fn parse_net_table(text: &str, protocol: Protocol) -> Vec<(RawSocket, u64)> {
    text.lines()
        .skip(1)
        .filter_map(|line| parse_net_line(line, protocol))
        .collect()
}

fn parse_net_line(line: &str, protocol: Protocol) -> Option<(RawSocket, u64)> {
    let fields: Vec<&str> = line.split_whitespace().collect();
    let (local, local_port) = parse_endpoint(fields.get(NET_LOCAL_FIELD)?)?;
    let (remote, remote_port) = parse_endpoint(fields.get(NET_REMOTE_FIELD)?)?;
    let state_code = u8::from_str_radix(fields.get(NET_STATE_FIELD)?, HEX_RADIX).ok()?;
    let inode = fields.get(NET_INODE_FIELD)?.parse::<u64>().ok()?;
    let state = match protocol {
        Protocol::Tcp => tcp_state_name(state_code),
        Protocol::Udp => None,
    };
    let socket = RawSocket {
        protocol,
        local,
        local_port,
        remote,
        remote_port,
        state,
        pid: None,
    };
    Some((socket, inode))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn socket_links_yield_their_inode() {
        assert_eq!(parse_socket_inode("socket:[123456]"), Some(123456));
        assert_eq!(parse_socket_inode("pipe:[123456]"), None);
        assert_eq!(parse_socket_inode("/dev/null"), None);
        assert_eq!(parse_socket_inode("socket:[abc]"), None);
    }

    #[cfg(target_endian = "little")]
    #[test]
    fn ipv4_hex_is_native_endian() {
        assert_eq!(
            parse_hex_address("0100007F"),
            Some(IpAddr::V4(Ipv4Addr::LOCALHOST))
        );
        assert_eq!(
            parse_endpoint("0100A8C0:1F90"),
            Some((IpAddr::V4(Ipv4Addr::new(192, 168, 0, 1)), 8080))
        );
    }

    #[cfg(target_endian = "little")]
    #[test]
    fn ipv6_hex_is_four_native_endian_words() {
        assert_eq!(
            parse_hex_address("00000000000000000000000001000000"),
            Some(IpAddr::V6(Ipv6Addr::LOCALHOST))
        );
        assert_eq!(
            parse_hex_address("B80D0120000000000000000001000000"),
            Some(IpAddr::V6("2001:db8::1".parse().unwrap()))
        );
    }

    #[cfg(target_endian = "little")]
    #[test]
    fn ipv4_mapped_ipv6_keeps_its_mapped_form() {
        let address = parse_hex_address("0000000000000000FFFF00000100007F").unwrap();
        assert_eq!(address.to_string(), "::ffff:127.0.0.1");
    }

    #[test]
    fn malformed_addresses_are_rejected() {
        assert_eq!(parse_hex_address("0100007"), None);
        assert_eq!(parse_hex_address("ZZ00007F"), None);
        assert_eq!(parse_endpoint("0100007F"), None);
        assert_eq!(parse_endpoint("0100007F:GGGG"), None);
    }

    #[test]
    fn every_tcp_state_code_maps_to_a_contract_name() {
        let expected = [
            (0x01, "ESTABLISHED"),
            (0x02, "SYN_SENT"),
            (0x03, "SYN_RECEIVED"),
            (0x04, "FIN_WAIT_1"),
            (0x05, "FIN_WAIT_2"),
            (0x06, "TIME_WAIT"),
            (0x07, "CLOSED"),
            (0x08, "CLOSE_WAIT"),
            (0x09, "LAST_ACK"),
            (0x0A, "LISTEN"),
            (0x0B, "CLOSING"),
            (0x0C, "SYN_RECEIVED"),
        ];
        for (code, name) in expected {
            assert_eq!(tcp_state_name(code), Some(name), "code {code:#04x}");
        }
        assert_eq!(tcp_state_name(0x00), None);
        assert_eq!(tcp_state_name(0x0D), None);
    }

    const TCP_FIXTURE: &str = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 41234 1 0000000000000000 100 0 0 10 0
   1: 0100007F:A3C2 0100007F:0CEA 01 00000000:00000000 00:00000000 00000000  1000        0 41299 1 0000000000000000 20 4 30 10 -1
   2: garbage line
";

    #[cfg(target_endian = "little")]
    #[test]
    fn tcp_table_rows_are_parsed_and_the_header_skipped() {
        let rows = parse_net_table(TCP_FIXTURE, Protocol::Tcp);
        assert_eq!(rows.len(), 2);
        let (listen, inode) = &rows[0];
        assert_eq!(*inode, 41234);
        assert_eq!(listen.local, IpAddr::V4(Ipv4Addr::LOCALHOST));
        assert_eq!(listen.local_port, 3306);
        assert_eq!(listen.remote_port, 0);
        assert_eq!(listen.state, Some("LISTEN"));
        let (established, inode) = &rows[1];
        assert_eq!(*inode, 41299);
        assert_eq!(established.local_port, 0xA3C2);
        assert_eq!(established.remote_port, 3306);
        assert_eq!(established.state, Some("ESTABLISHED"));
    }

    #[cfg(target_endian = "little")]
    #[test]
    fn udp6_table_rows_carry_no_state() {
        let text = "  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops
  12: 00000000000000000000000001000000:14E9 00000000000000000000000000000000:0000 07 00000000:00000000 00:00000000 00000000   101        0 777 2 0000000000000000 0
";
        let rows = parse_net_table(text, Protocol::Udp);
        assert_eq!(rows.len(), 1);
        let (socket, inode) = &rows[0];
        assert_eq!(*inode, 777);
        assert_eq!(socket.local, IpAddr::V6(Ipv6Addr::LOCALHOST));
        assert_eq!(socket.local_port, 5353);
        assert_eq!(socket.state, None);
        assert_eq!(socket.protocol, Protocol::Udp);
    }
}
