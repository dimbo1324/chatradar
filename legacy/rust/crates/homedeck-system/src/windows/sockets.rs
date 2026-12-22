//! IP Helper's owner-PID TCP and UDP tables.
//!
//! `unsafe` is confined to the FFI calls themselves. Every table is fetched into a
//! `Vec<u32>` and decoded with safe indexing, word offsets derived from the
//! `windows-sys` row types so a layout change cannot drift silently.
#![allow(unsafe_code)]

use std::ffi::c_void;
use std::io;
use std::mem::{offset_of, size_of};
use std::net::{IpAddr, Ipv4Addr, Ipv6Addr};

use windows_sys::Win32::Foundation::{ERROR_INSUFFICIENT_BUFFER, FALSE, NO_ERROR};
use windows_sys::Win32::NetworkManagement::IpHelper::{
    GetExtendedTcpTable, GetExtendedUdpTable, MIB_TCP_STATE_CLOSE_WAIT, MIB_TCP_STATE_CLOSED,
    MIB_TCP_STATE_CLOSING, MIB_TCP_STATE_DELETE_TCB, MIB_TCP_STATE_ESTAB, MIB_TCP_STATE_FIN_WAIT1,
    MIB_TCP_STATE_FIN_WAIT2, MIB_TCP_STATE_LAST_ACK, MIB_TCP_STATE_LISTEN, MIB_TCP_STATE_SYN_RCVD,
    MIB_TCP_STATE_SYN_SENT, MIB_TCP_STATE_TIME_WAIT, MIB_TCP6ROW_OWNER_PID, MIB_TCPROW_OWNER_PID,
    MIB_TCPTABLE_OWNER_PID, MIB_UDP6ROW_OWNER_PID, MIB_UDPROW_OWNER_PID, TCP_TABLE_OWNER_PID_ALL,
    UDP_TABLE_OWNER_PID,
};
use windows_sys::Win32::Networking::WinSock::{AF_INET, AF_INET6};

use crate::join::RawSocket;
use crate::model::{
    Protocol, STATE_CLOSE_WAIT, STATE_CLOSED, STATE_CLOSING, STATE_ESTABLISHED, STATE_FIN_WAIT_1,
    STATE_FIN_WAIT_2, STATE_LAST_ACK, STATE_LISTEN, STATE_SYN_RECEIVED, STATE_SYN_SENT,
    STATE_TIME_WAIT, SystemError,
};

const INITIAL_TABLE_BYTES: u32 = 16 * 1024;
/// The table can grow between the size query and the fetch; a handful of retries
/// absorbs that without looping forever on a pathological system.
const TABLE_ATTEMPTS: u32 = 8;
const WORD: usize = size_of::<u32>();
const PORT_MASK: u32 = 0xFFFF;

#[derive(Clone, Copy)]
enum Table {
    Tcp(u16),
    Udp(u16),
}

impl Table {
    fn call(self) -> &'static str {
        match self {
            Self::Tcp(_) => "GetExtendedTcpTable",
            Self::Udp(_) => "GetExtendedUdpTable",
        }
    }
}

/// Fetches one owner-PID table into 4-byte-aligned storage, growing the buffer while
/// the API reports it too small.
fn fetch_table(table: Table) -> Result<Vec<u32>, SystemError> {
    let mut size = INITIAL_TABLE_BYTES;
    for _ in 0..TABLE_ATTEMPTS {
        let mut buffer = vec![0u32; (size as usize).div_ceil(WORD)];
        let mut capacity = u32::try_from(buffer.len() * WORD).unwrap_or(u32::MAX);
        let pointer = buffer.as_mut_ptr().cast::<c_void>();
        let status = match table {
            // SAFETY: `pointer` addresses `capacity` writable bytes owned by `buffer`,
            // which outlives the call; `capacity` is a valid in/out pointer.
            Table::Tcp(family) => unsafe {
                GetExtendedTcpTable(
                    pointer,
                    &mut capacity,
                    FALSE,
                    u32::from(family),
                    TCP_TABLE_OWNER_PID_ALL,
                    0,
                )
            },
            // SAFETY: as above.
            Table::Udp(family) => unsafe {
                GetExtendedUdpTable(
                    pointer,
                    &mut capacity,
                    FALSE,
                    u32::from(family),
                    UDP_TABLE_OWNER_PID,
                    0,
                )
            },
        };
        match status {
            NO_ERROR => return Ok(buffer),
            ERROR_INSUFFICIENT_BUFFER => size = capacity.max(size.saturating_mul(2)),
            code => {
                return Err(SystemError::Os {
                    call: table.call(),
                    source: io::Error::from_raw_os_error(code as i32),
                });
            }
        }
    }
    Err(SystemError::BufferRace {
        call: table.call(),
        attempts: TABLE_ATTEMPTS,
    })
}

/// Rows of a fetched table: `dwNumEntries` first, then the row array at the offset
/// `windows-sys` gives for `table` (the same in all four table types).
fn rows(words: &[u32], row_bytes: usize) -> impl Iterator<Item = &[u32]> {
    let first_row = offset_of!(MIB_TCPTABLE_OWNER_PID, table) / WORD;
    let count = words.first().copied().unwrap_or(0) as usize;
    words
        .get(first_row..)
        .unwrap_or_default()
        .chunks_exact(row_bytes / WORD)
        .take(count)
}

fn word(row: &[u32], byte_offset: usize) -> u32 {
    row.get(byte_offset / WORD).copied().unwrap_or(0)
}

fn ipv6(row: &[u32], byte_offset: usize) -> Ipv6Addr {
    let mut bytes = [0u8; 16];
    for (index, chunk) in bytes.chunks_exact_mut(WORD).enumerate() {
        chunk.copy_from_slice(&word(row, byte_offset + index * WORD).to_ne_bytes());
    }
    Ipv6Addr::from(bytes)
}

fn ipv4(value: u32) -> Ipv4Addr {
    Ipv4Addr::from(value.to_ne_bytes())
}

/// The port sits in the low 16 bits of the DWORD, in network byte order.
fn port(value: u32) -> u16 {
    u16::from_be((value & PORT_MASK) as u16)
}

fn tcp_state_name(code: u32) -> Option<&'static str> {
    match i32::try_from(code).ok()? {
        MIB_TCP_STATE_CLOSED | MIB_TCP_STATE_DELETE_TCB => Some(STATE_CLOSED),
        MIB_TCP_STATE_LISTEN => Some(STATE_LISTEN),
        MIB_TCP_STATE_SYN_SENT => Some(STATE_SYN_SENT),
        MIB_TCP_STATE_SYN_RCVD => Some(STATE_SYN_RECEIVED),
        MIB_TCP_STATE_ESTAB => Some(STATE_ESTABLISHED),
        MIB_TCP_STATE_FIN_WAIT1 => Some(STATE_FIN_WAIT_1),
        MIB_TCP_STATE_FIN_WAIT2 => Some(STATE_FIN_WAIT_2),
        MIB_TCP_STATE_CLOSE_WAIT => Some(STATE_CLOSE_WAIT),
        MIB_TCP_STATE_CLOSING => Some(STATE_CLOSING),
        MIB_TCP_STATE_LAST_ACK => Some(STATE_LAST_ACK),
        MIB_TCP_STATE_TIME_WAIT => Some(STATE_TIME_WAIT),
        _ => None,
    }
}

fn owner(pid: u32) -> Option<u32> {
    Some(pid).filter(|&pid| pid != 0)
}

pub(crate) fn sockets() -> Result<Vec<RawSocket>, SystemError> {
    let mut sockets = Vec::new();

    let tcp4 = fetch_table(Table::Tcp(AF_INET))?;
    sockets.extend(
        rows(&tcp4, size_of::<MIB_TCPROW_OWNER_PID>()).map(|row| RawSocket {
            protocol: Protocol::Tcp,
            local: IpAddr::V4(ipv4(word(
                row,
                offset_of!(MIB_TCPROW_OWNER_PID, dwLocalAddr),
            ))),
            local_port: port(word(row, offset_of!(MIB_TCPROW_OWNER_PID, dwLocalPort))),
            remote: IpAddr::V4(ipv4(word(
                row,
                offset_of!(MIB_TCPROW_OWNER_PID, dwRemoteAddr),
            ))),
            remote_port: port(word(row, offset_of!(MIB_TCPROW_OWNER_PID, dwRemotePort))),
            state: tcp_state_name(word(row, offset_of!(MIB_TCPROW_OWNER_PID, dwState))),
            pid: owner(word(row, offset_of!(MIB_TCPROW_OWNER_PID, dwOwningPid))),
        }),
    );

    let tcp6 = fetch_table(Table::Tcp(AF_INET6))?;
    sockets.extend(
        rows(&tcp6, size_of::<MIB_TCP6ROW_OWNER_PID>()).map(|row| RawSocket {
            protocol: Protocol::Tcp,
            local: IpAddr::V6(ipv6(row, offset_of!(MIB_TCP6ROW_OWNER_PID, ucLocalAddr))),
            local_port: port(word(row, offset_of!(MIB_TCP6ROW_OWNER_PID, dwLocalPort))),
            remote: IpAddr::V6(ipv6(row, offset_of!(MIB_TCP6ROW_OWNER_PID, ucRemoteAddr))),
            remote_port: port(word(row, offset_of!(MIB_TCP6ROW_OWNER_PID, dwRemotePort))),
            state: tcp_state_name(word(row, offset_of!(MIB_TCP6ROW_OWNER_PID, dwState))),
            pid: owner(word(row, offset_of!(MIB_TCP6ROW_OWNER_PID, dwOwningPid))),
        }),
    );

    let udp4 = fetch_table(Table::Udp(AF_INET))?;
    sockets.extend(
        rows(&udp4, size_of::<MIB_UDPROW_OWNER_PID>()).map(|row| RawSocket {
            protocol: Protocol::Udp,
            local: IpAddr::V4(ipv4(word(
                row,
                offset_of!(MIB_UDPROW_OWNER_PID, dwLocalAddr),
            ))),
            local_port: port(word(row, offset_of!(MIB_UDPROW_OWNER_PID, dwLocalPort))),
            remote: IpAddr::V4(Ipv4Addr::UNSPECIFIED),
            remote_port: 0,
            state: None,
            pid: owner(word(row, offset_of!(MIB_UDPROW_OWNER_PID, dwOwningPid))),
        }),
    );

    let udp6 = fetch_table(Table::Udp(AF_INET6))?;
    sockets.extend(
        rows(&udp6, size_of::<MIB_UDP6ROW_OWNER_PID>()).map(|row| RawSocket {
            protocol: Protocol::Udp,
            local: IpAddr::V6(ipv6(row, offset_of!(MIB_UDP6ROW_OWNER_PID, ucLocalAddr))),
            local_port: port(word(row, offset_of!(MIB_UDP6ROW_OWNER_PID, dwLocalPort))),
            remote: IpAddr::V6(Ipv6Addr::UNSPECIFIED),
            remote_port: 0,
            state: None,
            pid: owner(word(row, offset_of!(MIB_UDP6ROW_OWNER_PID, dwOwningPid))),
        }),
    );

    Ok(sockets)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn row_layouts_are_whole_words() {
        for size in [
            size_of::<MIB_TCPROW_OWNER_PID>(),
            size_of::<MIB_TCP6ROW_OWNER_PID>(),
            size_of::<MIB_UDPROW_OWNER_PID>(),
            size_of::<MIB_UDP6ROW_OWNER_PID>(),
        ] {
            assert_eq!(size % WORD, 0);
        }
        assert_eq!(offset_of!(MIB_TCPTABLE_OWNER_PID, table), WORD);
    }

    #[test]
    fn ports_are_network_order_in_the_low_half() {
        let wire = u32::from(u16::to_be(8080)) | 0xABCD_0000;
        assert_eq!(port(wire), 8080);
    }

    #[test]
    fn rows_stop_at_the_reported_count() {
        let words = [2, 1, 2, 3, 4, 5, 6, 9, 9, 9];
        let decoded: Vec<_> = rows(&words, 3 * WORD).collect();
        assert_eq!(decoded, [&[1, 2, 3][..], &[4, 5, 6][..]]);
    }

    #[test]
    fn delete_tcb_reads_as_closed() {
        assert_eq!(tcp_state_name(12), Some("CLOSED"));
        assert_eq!(tcp_state_name(2), Some("LISTEN"));
        assert_eq!(tcp_state_name(99), None);
    }
}
