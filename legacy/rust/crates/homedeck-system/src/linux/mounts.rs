//! Which lines of `/proc/self/mounts` are volumes worth reporting.

use std::collections::{BTreeMap, HashSet};

/// Kernel-provided file systems that hold no user data.
const PSEUDO_TYPES: [&str; 25] = [
    "autofs",
    "binfmt_misc",
    "bpf",
    "cgroup",
    "cgroup2",
    "configfs",
    "debugfs",
    "devpts",
    "devtmpfs",
    "efivarfs",
    "fusectl",
    "hugetlbfs",
    "mqueue",
    "nsfs",
    "proc",
    "pstore",
    "ramfs",
    "rpc_pipefs",
    "securityfs",
    "selinuxfs",
    "squashfs",
    "sysfs",
    "tmpfs",
    "tracefs",
    "nfsd",
];

/// File systems reached over a network. Asking one for its size can hang, and is network
/// traffic.
const NETWORK_TYPES: [&str; 10] = [
    "9p",
    "afs",
    "ceph",
    "cifs",
    "glusterfs",
    "lustre",
    "ncpfs",
    "nfs",
    "nfs4",
    "smb3",
];

/// User-space file systems: desktop portals and remote mounts such as `fuse.sshfs`.
/// Local disks mounted through FUSE appear as `fuseblk`, without the dot.
const FUSE_PREFIX: &str = "fuse.";
const OCTAL_RADIX: u32 = 8;
const OCTAL_DIGITS: usize = 3;

#[derive(Debug, Clone, PartialEq, Eq)]
pub(crate) struct Mount {
    pub(crate) mount_point: String,
    pub(crate) file_system: String,
}

/// The kernel writes space, tab, newline and backslash as `\ooo`.
fn unescape(field: &str) -> String {
    let bytes = field.as_bytes();
    let mut output = Vec::with_capacity(bytes.len());
    let mut index = 0;
    while index < bytes.len() {
        let decoded = (bytes[index] == b'\\')
            .then(|| bytes.get(index + 1..index + 1 + OCTAL_DIGITS))
            .flatten()
            .and_then(|digits| std::str::from_utf8(digits).ok())
            .and_then(|digits| u8::from_str_radix(digits, OCTAL_RADIX).ok());
        match decoded {
            Some(byte) => {
                output.push(byte);
                index += 1 + OCTAL_DIGITS;
            }
            None => {
                output.push(bytes[index]);
                index += 1;
            }
        }
    }
    String::from_utf8_lossy(&output).into_owned()
}

fn is_volume(file_system: &str) -> bool {
    !PSEUDO_TYPES.contains(&file_system)
        && !NETWORK_TYPES.contains(&file_system)
        && !file_system.starts_with(FUSE_PREFIX)
}

/// A later mount on the same point hides the earlier one. A block device mounted in
/// several places (bind mounts, subvolumes) is reported once, at its first mount point
/// in path order.
pub(crate) fn parse_mounts(text: &str) -> Vec<Mount> {
    let mut by_point: BTreeMap<String, (String, String)> = BTreeMap::new();
    for line in text.lines() {
        let mut fields = line.split_whitespace();
        let (Some(device), Some(point), Some(file_system)) =
            (fields.next(), fields.next(), fields.next())
        else {
            continue;
        };
        by_point.insert(unescape(point), (unescape(device), file_system.to_owned()));
    }
    let mut devices = HashSet::new();
    by_point
        .into_iter()
        .filter(|(_, (_, file_system))| is_volume(file_system))
        .filter(|(_, (device, _))| !device.starts_with('/') || devices.insert(device.clone()))
        .map(|(mount_point, (_, file_system))| Mount {
            mount_point,
            file_system,
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn points(text: &str) -> Vec<(String, String)> {
        parse_mounts(text)
            .into_iter()
            .map(|mount| (mount.mount_point, mount.file_system))
            .collect()
    }

    #[test]
    fn pseudo_and_network_file_systems_are_left_out() {
        let text = "proc /proc proc rw 0 0
sysfs /sys sysfs rw 0 0
/dev/sda2 / ext4 rw 0 0
/dev/loop0 /snap/core squashfs ro 0 0
tmpfs /run tmpfs rw 0 0
server:/export /mnt/nfs nfs4 rw 0 0
//server/share /mnt/smb cifs rw 0 0
user@host:/ /mnt/ssh fuse.sshfs rw 0 0
/dev/sdb1 /mnt/win fuseblk rw 0 0
overlay /var/lib/docker/merged overlay rw 0 0
garbage
";
        let expected = [
            ("/", "ext4"),
            ("/mnt/win", "fuseblk"),
            ("/var/lib/docker/merged", "overlay"),
        ]
        .map(|(point, kind)| (point.to_owned(), kind.to_owned()));
        assert_eq!(points(text), expected);
    }

    #[test]
    fn a_device_is_listed_once_and_a_later_mount_hides_an_earlier_one() {
        let text = "/dev/sda2 / btrfs rw 0 0
/dev/sda2 /home btrfs rw 0 0
/dev/sdc1 /data ext4 rw 0 0
/dev/sdd1 /data xfs rw 0 0
/dev/sde1 /media ext4 rw 0 0
tmpfs /media tmpfs rw 0 0
";
        let expected = [("/", "btrfs"), ("/data", "xfs")]
            .map(|(point, kind)| (point.to_owned(), kind.to_owned()));
        assert_eq!(points(text), expected);
    }

    #[test]
    fn octal_escapes_are_decoded() {
        assert_eq!(unescape(r"/media/My\040Disk"), "/media/My Disk");
        assert_eq!(unescape(r"a\134b\011c"), "a\\b\tc");
        assert_eq!(unescape(r"/caf\303\251"), "/café");
        assert_eq!(unescape(r"trailing\04"), r"trailing\04");
        assert_eq!(unescape(r"\999"), r"\999");
    }
}
