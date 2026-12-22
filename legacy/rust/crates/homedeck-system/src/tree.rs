//! Parent and child links. A parent pid is only a number: once the parent exits it can
//! be reused (Windows never rewrites it), so a link is judged by start times.

use std::collections::{HashMap, HashSet};

use crate::model::ProcessInfo;

/// Both start times are known and show the child cannot be this parent's.
fn disproven(parent: &ProcessInfo, child: &ProcessInfo) -> bool {
    matches!(
        (parent.started_at_ms, child.started_at_ms),
        (Some(parent), Some(child)) if child < parent
    )
}

/// Both start times are known and consistent with the link.
fn verified(parent: &ProcessInfo, child: &ProcessInfo) -> bool {
    matches!(
        (parent.started_at_ms, child.started_at_ms),
        (Some(parent), Some(child)) if child >= parent
    )
}

fn children_by_parent<'a>(
    processes: impl Iterator<Item = &'a ProcessInfo>,
) -> HashMap<u32, Vec<&'a ProcessInfo>> {
    let mut children: HashMap<u32, Vec<&ProcessInfo>> = HashMap::new();
    for process in processes {
        if let Some(parent) = process.parent_pid {
            children.entry(parent).or_default().push(process);
        }
    }
    children
}

/// `own_pid` with its ancestors and descendants. This set is used to refuse actions, so
/// a link counts unless start times disprove it.
pub(crate) fn own_family<'a>(
    processes: impl Iterator<Item = &'a ProcessInfo> + Clone,
    own_pid: u32,
) -> HashSet<u32> {
    let by_pid: HashMap<u32, &ProcessInfo> = processes
        .clone()
        .map(|process| (process.pid, process))
        .collect();
    let children = children_by_parent(processes);
    let mut family = HashSet::from([own_pid]);
    let Some(own) = by_pid.get(&own_pid).copied() else {
        return family;
    };

    let mut child = own;
    while let Some(parent) = child.parent_pid.and_then(|pid| by_pid.get(&pid).copied()) {
        if disproven(parent, child) || !family.insert(parent.pid) {
            break;
        }
        child = parent;
    }

    let mut pending = vec![own];
    while let Some(parent) = pending.pop() {
        for &child in children.get(&parent.pid).into_iter().flatten() {
            if !disproven(parent, child) && family.insert(child.pid) {
                pending.push(child);
            }
        }
    }
    family
}

/// The actionable tree under `root`, every descendant before its parent and `root` last.
/// This list is acted on, so a link counts only when start times confirm it, and a
/// protected process is left out together with everything below it.
pub(crate) fn descendants_first<'a>(
    processes: &'a [ProcessInfo],
    root: &'a ProcessInfo,
) -> Vec<&'a ProcessInfo> {
    let children = children_by_parent(processes.iter());
    let mut visited = HashSet::from([root.pid]);
    let mut ordered = Vec::new();
    // `true` marks a node whose children have already been pushed above it.
    let mut stack = vec![(root, false)];
    while let Some((process, expanded)) = stack.pop() {
        if expanded {
            ordered.push(process);
            continue;
        }
        stack.push((process, true));
        for &child in children.get(&process.pid).into_iter().flatten().rev() {
            if child.protection.is_none() && verified(process, child) && visited.insert(child.pid) {
                stack.push((child, false));
            }
        }
    }
    ordered
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::model::Protection;

    fn process(pid: u32, parent: Option<u32>, started: Option<u64>) -> ProcessInfo {
        let mut info = ProcessInfo::bare(pid, format!("p{pid}"));
        info.parent_pid = parent;
        info.started_at_ms = started;
        info
    }

    fn tree_of(processes: &[ProcessInfo], root: u32) -> Vec<u32> {
        let root = processes.iter().find(|p| p.pid == root).unwrap();
        descendants_first(processes, root)
            .iter()
            .map(|p| p.pid)
            .collect()
    }

    fn family(processes: &[ProcessInfo], own: u32) -> Vec<u32> {
        let mut family: Vec<u32> = own_family(processes.iter(), own).into_iter().collect();
        family.sort_unstable();
        family
    }

    #[test]
    fn descendants_come_before_their_parents_and_the_root_is_last() {
        let processes = [
            process(10, None, Some(1)),
            process(20, Some(10), Some(2)),
            process(30, Some(10), Some(3)),
            process(40, Some(20), Some(4)),
            process(50, Some(40), Some(5)),
            process(60, Some(99), Some(6)),
        ];
        assert_eq!(tree_of(&processes, 10), [50, 40, 20, 30, 10]);
        assert_eq!(tree_of(&processes, 20), [50, 40, 20]);
        assert_eq!(tree_of(&processes, 30), [30]);
    }

    #[test]
    fn a_child_older_than_its_parent_is_not_a_child() {
        let processes = [
            process(10, None, Some(100)),
            process(20, Some(10), Some(99)),
            process(30, Some(20), Some(200)),
            process(40, Some(10), Some(100)),
        ];
        assert_eq!(tree_of(&processes, 10), [40, 10]);
    }

    #[test]
    fn an_unverifiable_link_is_not_acted_on() {
        let processes = [
            process(10, None, Some(1)),
            process(20, Some(10), None),
            process(30, Some(20), Some(3)),
        ];
        assert_eq!(tree_of(&processes, 10), [10]);
    }

    #[test]
    fn a_protected_process_hides_its_whole_subtree() {
        let mut processes = [
            process(10, None, Some(1)),
            process(20, Some(10), Some(2)),
            process(30, Some(20), Some(3)),
            process(40, Some(10), Some(4)),
        ];
        processes[1].protection = Some(Protection::OtherUser);
        assert_eq!(tree_of(&processes, 10), [40, 10]);
    }

    #[test]
    fn cycles_terminate_and_list_each_process_once() {
        let processes = [
            process(10, Some(30), Some(5)),
            process(20, Some(10), Some(5)),
            process(30, Some(20), Some(5)),
            process(40, Some(40), Some(5)),
        ];
        assert_eq!(tree_of(&processes, 10), [30, 20, 10]);
        assert_eq!(tree_of(&processes, 40), [40]);
        assert_eq!(family(&processes, 10), [10, 20, 30]);
        assert_eq!(family(&processes, 40), [40]);
    }

    #[test]
    fn a_long_chain_does_not_overflow_the_stack() {
        let processes: Vec<ProcessInfo> = (1..=100_000)
            .map(|pid| process(pid, Some(pid - 1), Some(u64::from(pid))))
            .collect();
        let ordered = tree_of(&processes, 1);
        assert_eq!(ordered.len(), 100_000);
        assert_eq!(ordered.first(), Some(&100_000));
        assert_eq!(ordered.last(), Some(&1));
    }

    #[test]
    fn the_family_keeps_links_that_cannot_be_disproven() {
        let processes = [
            process(10, None, Some(1)),
            process(20, Some(10), None),
            process(30, Some(20), Some(3)),
            process(40, Some(30), None),
        ];
        assert_eq!(family(&processes, 30), [10, 20, 30, 40]);
    }

    #[test]
    fn the_family_of_an_unlisted_process_is_itself() {
        assert_eq!(family(&[process(10, Some(7), Some(1))], 7), [7]);
    }
}
