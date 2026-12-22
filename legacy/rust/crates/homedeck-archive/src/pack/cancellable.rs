//! A reader that stops handing out bytes once the run is cancelled, so cancelling is
//! noticed inside one huge member and not only between members.

use std::io::{self, Read};

use homedeck_core::CancellationToken;

use crate::error::ArchiveError;

pub(crate) struct CancellableRead<'a, R> {
    inner: R,
    cancel: &'a CancellationToken,
}

impl<'a, R> CancellableRead<'a, R> {
    pub(crate) fn new(inner: R, cancel: &'a CancellationToken) -> Self {
        Self { inner, cancel }
    }
}

impl<R: Read> Read for CancellableRead<'_, R> {
    fn read(&mut self, buffer: &mut [u8]) -> io::Result<usize> {
        if self.cancel.is_cancelled() {
            // Not `ErrorKind::Interrupted`: `io::copy` retries that kind forever.
            return Err(io::Error::other("cancelled"));
        }
        self.inner.read(buffer)
    }
}

/// What a failed copy of one member means: the run was cancelled, or the copy failed.
pub(crate) fn copy_failure(
    cancel: &CancellationToken,
    fallback: impl FnOnce() -> ArchiveError,
) -> ArchiveError {
    if cancel.is_cancelled() {
        ArchiveError::Cancelled
    } else {
        fallback()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn bytes_flow_until_the_token_is_cancelled() {
        let cancel = CancellationToken::new();
        let mut reader = CancellableRead::new(&b"abcdef"[..], &cancel);
        let mut buffer = [0u8; 3];
        assert_eq!(reader.read(&mut buffer).unwrap(), 3);
        cancel.cancel();
        let error = reader.read(&mut buffer).unwrap_err();
        assert_ne!(error.kind(), io::ErrorKind::Interrupted);
    }

    #[test]
    fn a_copy_through_it_stops_instead_of_retrying() {
        let cancel = CancellationToken::new();
        cancel.cancel();
        let mut reader = CancellableRead::new(&[0u8; 1 << 20][..], &cancel);
        let mut sink = Vec::new();
        assert!(io::copy(&mut reader, &mut sink).is_err());
        assert!(sink.is_empty());
    }

    #[test]
    fn an_uncancelled_copy_is_complete() {
        let cancel = CancellationToken::new();
        let data = vec![7u8; 100_000];
        let mut reader = CancellableRead::new(&data[..], &cancel);
        let mut sink = Vec::new();
        assert_eq!(io::copy(&mut reader, &mut sink).unwrap(), 100_000);
        assert_eq!(sink, data);
    }

    #[test]
    fn a_failure_while_cancelled_is_the_cancelled_outcome() {
        let cancel = CancellationToken::new();
        let failed = || ArchiveError::RarToolMissing;
        assert!(matches!(
            copy_failure(&cancel, failed),
            ArchiveError::RarToolMissing
        ));
        cancel.cancel();
        assert!(matches!(
            copy_failure(&cancel, failed),
            ArchiveError::Cancelled
        ));
    }
}
