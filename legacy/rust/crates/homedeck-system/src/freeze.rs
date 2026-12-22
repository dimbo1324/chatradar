//! Suspending a process thread by thread, all or nothing. The thread calls are behind a
//! trait so the rollback paths can be exercised without making a real thread refuse.

use std::collections::HashSet;
use std::io;

use crate::action::ActionError;

/// A process may start threads while it is being suspended; each pass picks those up.
const SUSPEND_PASSES: u32 = 16;

pub(crate) trait ThreadControl {
    type Thread;

    /// Ids of the threads the process has right now.
    fn list(&self) -> Result<Vec<u32>, ActionError>;
    /// `None` if the thread has exited since it was listed.
    fn open(&self, id: u32) -> Result<Option<Self::Thread>, ActionError>;
    /// `false` if the thread has exited and there is nothing to suspend.
    fn suspend(&self, thread: &Self::Thread) -> Result<bool, ActionError>;
    /// Undoes one suspension; `false` if the thread has exited.
    fn resume(&self, thread: &Self::Thread) -> Result<bool, ActionError>;
}

/// Adds one suspension to every thread, or to none: on any failure the threads already
/// suspended are resumed and the failure is reported as an OS error.
pub(crate) fn suspend_all<C: ThreadControl>(control: &C) -> Result<(), ActionError> {
    // The handles are held until the end, which also keeps their ids from being reused.
    let mut held = Vec::new();
    let Err(failure) = suspend_passes(control, &mut held) else {
        return Ok(());
    };
    // Every thread gets its resume attempt. A thread that could not be put back matters
    // more than the failure that started the rollback, so it is what gets reported.
    let mut stuck = None;
    for thread in held.iter().rev() {
        if let Err(error) = control.resume(thread) {
            stuck.get_or_insert(error);
        }
    }
    Err(match stuck {
        Some(error) => ActionError::LeftSuspended {
            call: "rolling back a partial suspend",
            source: io::Error::other(error.to_string()),
        },
        None => as_os("suspending every thread", &failure),
    })
}

fn suspend_passes<C: ThreadControl>(
    control: &C,
    held: &mut Vec<C::Thread>,
) -> Result<(), ActionError> {
    let mut seen = HashSet::new();
    for _ in 0..SUSPEND_PASSES {
        let mut found_new = false;
        for id in control.list()? {
            if !seen.insert(id) {
                continue;
            }
            found_new = true;
            let Some(thread) = control.open(id)? else {
                continue;
            };
            if control.suspend(&thread)? {
                held.push(thread);
            }
        }
        if !found_new {
            return Ok(());
        }
    }
    Err(ActionError::Os {
        call: "suspending every thread",
        source: io::Error::other("the process kept starting new threads"),
    })
}

/// Undoes exactly one suspension of every thread. A failing thread does not stop the
/// others from being resumed.
pub(crate) fn resume_all<C: ThreadControl>(control: &C) -> Result<(), ActionError> {
    let mut seen = HashSet::new();
    let mut failure = None;
    for id in control.list()? {
        if !seen.insert(id) {
            continue;
        }
        let resumed = control.open(id).and_then(|thread| match thread {
            Some(thread) => control.resume(&thread),
            None => Ok(false),
        });
        if let Err(error) = resumed {
            failure.get_or_insert(error);
        }
    }
    failure.map_or(Ok(()), |error| Err(as_os("resuming every thread", &error)))
}

fn as_os(call: &'static str, cause: &ActionError) -> ActionError {
    ActionError::Os {
        call,
        source: io::Error::other(cause.to_string()),
    }
}

#[cfg(test)]
mod tests {
    use std::cell::RefCell;
    use std::collections::{BTreeMap, VecDeque};

    use super::*;

    #[derive(Default)]
    struct Fake {
        listings: RefCell<VecDeque<Vec<u32>>>,
        counts: RefCell<BTreeMap<u32, i32>>,
        refuse_open: Option<u32>,
        refuse_suspend: Option<u32>,
        refuse_resume: Option<u32>,
        exited: Vec<u32>,
        endless: bool,
        next: RefCell<u32>,
    }

    impl Fake {
        fn new(listings: &[&[u32]]) -> Self {
            Self {
                listings: RefCell::new(listings.iter().map(|ids| ids.to_vec()).collect()),
                ..Self::default()
            }
        }

        fn counts(&self) -> Vec<(u32, i32)> {
            self.counts.borrow().clone().into_iter().collect()
        }
    }

    fn refused() -> ActionError {
        ActionError::AccessDenied { pid: 1 }
    }

    impl ThreadControl for Fake {
        type Thread = u32;

        fn list(&self) -> Result<Vec<u32>, ActionError> {
            if self.endless {
                *self.next.borrow_mut() += 1;
                return Ok(vec![*self.next.borrow()]);
            }
            let mut listings = self.listings.borrow_mut();
            if listings.len() > 1 {
                Ok(listings.pop_front().unwrap_or_default())
            } else {
                Ok(listings.front().cloned().unwrap_or_default())
            }
        }

        fn open(&self, id: u32) -> Result<Option<u32>, ActionError> {
            if self.refuse_open == Some(id) {
                return Err(refused());
            }
            Ok((!self.exited.contains(&id)).then_some(id))
        }

        fn suspend(&self, thread: &u32) -> Result<bool, ActionError> {
            if self.refuse_suspend == Some(*thread) {
                return Err(refused());
            }
            *self.counts.borrow_mut().entry(*thread).or_default() += 1;
            Ok(true)
        }

        fn resume(&self, thread: &u32) -> Result<bool, ActionError> {
            if self.refuse_resume == Some(*thread) {
                return Err(refused());
            }
            *self.counts.borrow_mut().entry(*thread).or_default() -= 1;
            Ok(true)
        }
    }

    #[test]
    fn every_thread_is_suspended_exactly_once_including_late_ones() {
        let fake = Fake::new(&[&[1, 2], &[1, 2, 3], &[1, 2, 3]]);
        suspend_all(&fake).unwrap();
        assert_eq!(fake.counts(), [(1, 1), (2, 1), (3, 1)]);
    }

    #[test]
    fn an_exited_thread_is_skipped() {
        let mut fake = Fake::new(&[&[1, 2]]);
        fake.exited = vec![2];
        suspend_all(&fake).unwrap();
        assert_eq!(fake.counts(), [(1, 1)]);
    }

    #[test]
    fn a_refused_suspend_rolls_the_others_back_and_reports_os() {
        let mut fake = Fake::new(&[&[1, 2, 3]]);
        fake.refuse_suspend = Some(3);
        let error = suspend_all(&fake).unwrap_err();
        assert_eq!(error.code(), "os");
        assert_eq!(fake.counts(), [(1, 0), (2, 0)]);
    }

    #[test]
    fn a_refused_open_rolls_the_others_back() {
        let mut fake = Fake::new(&[&[1, 2, 3]]);
        fake.refuse_open = Some(2);
        let error = suspend_all(&fake).unwrap_err();
        assert_eq!(error.code(), "os");
        assert!(!error.left_suspended());
        assert_eq!(fake.counts(), [(1, 0)]);
    }

    #[test]
    fn a_failed_rollback_is_named_and_the_rest_are_still_resumed() {
        let mut fake = Fake::new(&[&[1, 2, 3]]);
        fake.refuse_suspend = Some(3);
        fake.refuse_resume = Some(2);
        let error = suspend_all(&fake).unwrap_err();
        assert!(error.to_string().contains("rolling back"), "{error}");
        assert!(error.left_suspended());
        assert_eq!(error.code(), "os");
        assert_eq!(fake.counts(), [(1, 0), (2, 1)]);
    }

    #[test]
    fn a_process_that_never_stops_spawning_is_rolled_back() {
        let fake = Fake {
            endless: true,
            ..Fake::default()
        };
        assert_eq!(suspend_all(&fake).unwrap_err().code(), "os");
        assert_eq!(fake.counts().len(), SUSPEND_PASSES as usize);
        assert!(fake.counts().iter().all(|&(_, count)| count == 0));
    }

    #[test]
    fn resume_undoes_one_suspension_per_thread_even_if_listed_twice() {
        let fake = Fake::new(&[&[1, 2, 2]]);
        fake.counts.borrow_mut().extend([(1, 2), (2, 1)]);
        resume_all(&fake).unwrap();
        assert_eq!(fake.counts(), [(1, 1), (2, 0)]);
    }

    #[test]
    fn resume_carries_on_past_a_failing_thread_and_reports_it() {
        let mut fake = Fake::new(&[&[1, 2, 3]]);
        fake.counts.borrow_mut().extend([(1, 1), (2, 1), (3, 1)]);
        fake.refuse_resume = Some(1);
        assert_eq!(resume_all(&fake).unwrap_err().code(), "os");
        assert_eq!(fake.counts(), [(1, 1), (2, 0), (3, 0)]);
    }
}
