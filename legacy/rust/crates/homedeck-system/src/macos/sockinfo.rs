//! `#[repr(C)]` mirrors of the parts of XNU's `bsd/sys/proc_info.h` that `libc` does not
//! declare: `struct socket_fdinfo` and what it contains. Field names and order follow
//! the header exactly; the sizes asserted below are the header's, on both x86_64 and
//! arm64 (the layout has no pointer-sized members, so the two agree).
//!
//! | struct            | bytes | note                                              |
//! |-------------------|-------|---------------------------------------------------|
//! | `proc_fileinfo`   | 24    |                                                   |
//! | `vinfo_stat`      | 136   | from `libc`                                       |
//! | `sockbuf_info`    | 24    |                                                   |
//! | `in_sockinfo`     | 80    | `insi_laddr` at 48, `insi_faddr` at 32            |
//! | `tcp_sockinfo`    | 120   |                                                   |
//! | `soi_proto` union | 528   | sized by its largest member, `un_sockinfo`        |
//! | `socket_info`     | 768   | `soi_kind` at 232, `soi_proto` at 240             |
//! | `socket_fdinfo`   | 792   | `PROC_PIDFDSOCKETINFO_SIZE`                       |
#![allow(
    dead_code,
    reason = "fields exist to reproduce the kernel's layout, not all are read"
)]
#![allow(unsafe_code)]

use std::ffi::c_int;
use std::mem::{offset_of, size_of};

pub(crate) use libc::{AF_INET, AF_INET6, IPPROTO_TCP, IPPROTO_UDP};

pub(crate) const PROC_PIDFDSOCKETINFO: c_int = 3;
pub(crate) const SOCKINFO_IN: c_int = 1;
pub(crate) const SOCKINFO_TCP: c_int = 2;
pub(crate) const INI_IPV4: u8 = 0x1;

const TSI_T_NTIMERS: usize = 4;
/// `sizeof(struct un_sockinfo)`, the largest member of `soi_proto`, in 8-byte words.
const SOI_PROTO_WORDS: usize = 66;

#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) struct ProcFileInfo {
    fi_openflags: u32,
    fi_status: u32,
    fi_offset: i64,
    fi_type: i32,
    fi_guardflags: u32,
}

#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) struct SockbufInfo {
    sbi_cc: u32,
    sbi_hiwat: u32,
    sbi_mbcnt: u32,
    sbi_mbmax: u32,
    sbi_lowat: u32,
    sbi_flags: i16,
    sbi_timeo: i16,
}

/// `union { struct in4in6_addr ina_46; struct in6_addr ina_6; }`: both members are 16
/// bytes with 4-byte alignment, and an IPv4 address is the last 4 bytes of `ina_46`.
#[repr(C, align(4))]
#[derive(Clone, Copy)]
pub(crate) struct In46Addr {
    pub(crate) bytes: [u8; 16],
}

#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) struct InSockInfoV4 {
    in4_tos: u8,
}

#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) struct InSockInfoV6 {
    in6_hlim: u8,
    in6_cksum: c_int,
    in6_ifindex: u16,
    in6_hops: i16,
}

#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) struct InSockInfo {
    pub(crate) insi_fport: c_int,
    pub(crate) insi_lport: c_int,
    insi_gencnt: u64,
    insi_flags: u32,
    insi_flow: u32,
    pub(crate) insi_vflag: u8,
    insi_ip_ttl: u8,
    rfu_1: u32,
    pub(crate) insi_faddr: In46Addr,
    pub(crate) insi_laddr: In46Addr,
    insi_v4: InSockInfoV4,
    insi_v6: InSockInfoV6,
}

#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) struct TcpSockInfo {
    pub(crate) tcpsi_ini: InSockInfo,
    pub(crate) tcpsi_state: c_int,
    tcpsi_timer: [c_int; TSI_T_NTIMERS],
    tcpsi_mss: c_int,
    tcpsi_flags: u32,
    rfu_1: u32,
    tcpsi_tp: u64,
}

/// Only the two internet members are read; `largest` stands in for `un_sockinfo` and the
/// rest so the union has the kernel's size.
#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) union SoiProto {
    pub(crate) pri_in: InSockInfo,
    pub(crate) pri_tcp: TcpSockInfo,
    largest: [u64; SOI_PROTO_WORDS],
}

#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) struct SocketInfo {
    soi_stat: libc::vinfo_stat,
    soi_so: u64,
    soi_pcb: u64,
    soi_type: c_int,
    pub(crate) soi_protocol: c_int,
    pub(crate) soi_family: c_int,
    soi_options: i16,
    soi_linger: i16,
    soi_state: i16,
    soi_qlen: i16,
    soi_incqlen: i16,
    soi_qlimit: i16,
    soi_timeo: i16,
    soi_error: u16,
    soi_oobmark: u32,
    soi_rcv: SockbufInfo,
    soi_snd: SockbufInfo,
    pub(crate) soi_kind: c_int,
    rfu_1: u32,
    pub(crate) soi_proto: SoiProto,
}

#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) struct SocketFdInfo {
    pfi: ProcFileInfo,
    pub(crate) psi: SocketInfo,
}

impl SocketFdInfo {
    pub(crate) fn zeroed() -> Self {
        // SAFETY: every field, recursively, is an integer, an array of integers, or a
        // union of those, so all-zero bytes are a valid value.
        unsafe { std::mem::zeroed() }
    }
}

const _: () = assert!(size_of::<ProcFileInfo>() == 24);
const _: () = assert!(size_of::<libc::vinfo_stat>() == 136);
const _: () = assert!(size_of::<SockbufInfo>() == 24);
const _: () = assert!(size_of::<In46Addr>() == 16);
const _: () = assert!(size_of::<InSockInfo>() == 80);
const _: () = assert!(offset_of!(InSockInfo, insi_vflag) == 24);
const _: () = assert!(offset_of!(InSockInfo, insi_faddr) == 32);
const _: () = assert!(offset_of!(InSockInfo, insi_laddr) == 48);
const _: () = assert!(size_of::<TcpSockInfo>() == 120);
const _: () = assert!(offset_of!(TcpSockInfo, tcpsi_state) == 80);
const _: () = assert!(size_of::<SoiProto>() == 528);
const _: () = assert!(size_of::<SocketInfo>() == 768);
const _: () = assert!(offset_of!(SocketInfo, soi_protocol) == 156);
const _: () = assert!(offset_of!(SocketInfo, soi_family) == 160);
const _: () = assert!(offset_of!(SocketInfo, soi_kind) == 232);
const _: () = assert!(offset_of!(SocketInfo, soi_proto) == 240);
const _: () = assert!(size_of::<SocketFdInfo>() == 792);
