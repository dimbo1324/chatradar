use std::cmp::Ordering;
use std::collections::HashMap;
use std::net::IpAddr;

use crate::model::{IPV4, IPV6, PortInfo, ProcessInfo, Protocol};

/// One socket as the OS table reports it, before presentation rules are applied.
#[derive(Debug, Clone, PartialEq, Eq)]
pub(crate) struct RawSocket {
    pub(crate) protocol: Protocol,
    pub(crate) local: IpAddr,
    pub(crate) local_port: u16,
    pub(crate) remote: IpAddr,
    pub(crate) remote_port: u16,
    pub(crate) state: Option<&'static str>,
    pub(crate) pid: Option<u32>,
}

impl RawSocket {
    pub(crate) fn into_port_info(self) -> PortInfo {
        let ip_version = match self.local {
            IpAddr::V4(_) => IPV4,
            IpAddr::V6(_) => IPV6,
        };
        let connected = self.remote_port != 0 || !self.remote.is_unspecified();
        let (remote_address, remote_port) = match self.protocol {
            Protocol::Tcp if connected => (Some(self.remote.to_string()), Some(self.remote_port)),
            _ => (None, None),
        };
        let state = match self.protocol {
            Protocol::Tcp => self.state.map(str::to_owned),
            Protocol::Udp => None,
        };
        PortInfo {
            protocol: self.protocol,
            ip_version,
            local_address: self.local.to_string(),
            local_port: self.local_port,
            remote_address,
            remote_port,
            state,
            pid: self.pid,
            process_name: None,
        }
    }
}

pub(crate) fn sort_processes(processes: &mut [ProcessInfo]) {
    processes.sort_by_key(|process| process.pid);
}

pub(crate) fn finish_ports(sockets: Vec<RawSocket>, processes: &[ProcessInfo]) -> Vec<PortInfo> {
    let names: HashMap<u32, &str> = processes
        .iter()
        .map(|process| (process.pid, process.name.as_str()))
        .collect();
    let mut ports: Vec<PortInfo> = sockets
        .into_iter()
        .map(|socket| {
            let mut port = socket.into_port_info();
            port.process_name = port
                .pid
                .and_then(|pid| names.get(&pid))
                .filter(|name| !name.is_empty())
                .map(|name| (*name).to_owned());
            port
        })
        .collect();
    ports.sort_by(compare_ports);
    ports
}

fn protocol_rank(protocol: Protocol) -> u8 {
    match protocol {
        Protocol::Tcp => 0,
        Protocol::Udp => 1,
    }
}

fn compare_ports(left: &PortInfo, right: &PortInfo) -> Ordering {
    protocol_rank(left.protocol)
        .cmp(&protocol_rank(right.protocol))
        .then(left.local_port.cmp(&right.local_port))
        .then_with(|| left.local_address.cmp(&right.local_address))
        .then(left.ip_version.cmp(&right.ip_version))
        .then_with(|| left.remote_address.cmp(&right.remote_address))
        .then(left.remote_port.cmp(&right.remote_port))
        .then(left.pid.cmp(&right.pid))
}

#[cfg(test)]
mod tests {
    use std::net::{Ipv4Addr, Ipv6Addr};

    use super::*;

    fn process(pid: u32, name: &str) -> ProcessInfo {
        ProcessInfo::bare(pid, name.to_owned())
    }

    fn socket(protocol: Protocol, local: IpAddr, port: u16, pid: Option<u32>) -> RawSocket {
        RawSocket {
            protocol,
            local,
            local_port: port,
            remote: IpAddr::V4(Ipv4Addr::UNSPECIFIED),
            remote_port: 0,
            state: Some(crate::model::STATE_LISTEN),
            pid,
        }
    }

    #[test]
    fn process_names_are_joined_by_pid() {
        let processes = [process(10, "server"), process(20, "")];
        let sockets = vec![
            socket(Protocol::Tcp, Ipv4Addr::LOCALHOST.into(), 80, Some(10)),
            socket(Protocol::Tcp, Ipv4Addr::LOCALHOST.into(), 81, Some(20)),
            socket(Protocol::Tcp, Ipv4Addr::LOCALHOST.into(), 82, Some(30)),
            socket(Protocol::Tcp, Ipv4Addr::LOCALHOST.into(), 83, None),
        ];
        let ports = finish_ports(sockets, &processes);
        let names: Vec<_> = ports.iter().map(|p| p.process_name.as_deref()).collect();
        assert_eq!(names, [Some("server"), None, None, None]);
    }

    #[test]
    fn ports_sort_by_protocol_then_port_then_address() {
        let sockets = vec![
            socket(Protocol::Udp, Ipv4Addr::LOCALHOST.into(), 53, None),
            socket(Protocol::Tcp, Ipv4Addr::new(10, 0, 0, 1).into(), 443, None),
            socket(Protocol::Tcp, Ipv4Addr::LOCALHOST.into(), 443, None),
            socket(Protocol::Tcp, Ipv6Addr::LOCALHOST.into(), 22, None),
        ];
        let ports = finish_ports(sockets, &[]);
        let keys: Vec<_> = ports
            .iter()
            .map(|p| (p.protocol, p.local_port, p.local_address.as_str()))
            .collect();
        assert_eq!(
            keys,
            [
                (Protocol::Tcp, 22, "::1"),
                (Protocol::Tcp, 443, "10.0.0.1"),
                (Protocol::Tcp, 443, "127.0.0.1"),
                (Protocol::Udp, 53, "127.0.0.1"),
            ]
        );
    }

    #[test]
    fn processes_sort_by_pid() {
        let mut processes = vec![process(3, "c"), process(1, "a"), process(2, "b")];
        sort_processes(&mut processes);
        let pids: Vec<_> = processes.iter().map(|p| p.pid).collect();
        assert_eq!(pids, [1, 2, 3]);
    }

    #[test]
    fn an_unconnected_tcp_socket_has_no_remote_end() {
        let port = socket(Protocol::Tcp, Ipv4Addr::LOCALHOST.into(), 80, None).into_port_info();
        assert_eq!(port.remote_address, None);
        assert_eq!(port.remote_port, None);
        assert_eq!(port.state.as_deref(), Some("LISTEN"));
        assert_eq!(port.ip_version, 4);
    }

    #[test]
    fn a_connected_tcp_socket_keeps_its_remote_end() {
        let mut raw = socket(Protocol::Tcp, Ipv6Addr::LOCALHOST.into(), 5000, None);
        raw.remote = Ipv6Addr::LOCALHOST.into();
        raw.remote_port = 6000;
        raw.state = Some(crate::model::STATE_ESTABLISHED);
        let port = raw.into_port_info();
        assert_eq!(port.remote_address.as_deref(), Some("::1"));
        assert_eq!(port.remote_port, Some(6000));
        assert_eq!(port.ip_version, 6);
    }

    #[test]
    fn udp_never_reports_a_remote_end_or_a_state() {
        let mut raw = socket(Protocol::Udp, Ipv4Addr::LOCALHOST.into(), 53, None);
        raw.remote = Ipv4Addr::new(8, 8, 8, 8).into();
        raw.remote_port = 53;
        let port = raw.into_port_info();
        assert_eq!(port.remote_address, None);
        assert_eq!(port.remote_port, None);
        assert_eq!(port.state, None);
    }

    #[test]
    fn protocol_serializes_lowercase() {
        let text = serde_json::to_string(&[Protocol::Tcp, Protocol::Udp]).unwrap();
        assert_eq!(text, r#"["tcp","udp"]"#);
    }
}
