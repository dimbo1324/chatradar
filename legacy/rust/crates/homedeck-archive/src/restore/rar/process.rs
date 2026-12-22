//! A running RAR tool whose standard output is read here. The tool writes nothing to
//! disk: it only prints, so no path, link or limit is ever its decision.

use std::ffi::OsStr;
use std::fs::File;
use std::io::{self, Read, Seek, SeekFrom};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, ExitStatus, Stdio};
use std::sync::mpsc::{Receiver, RecvTimeoutError, SyncSender, sync_channel};
use std::thread::JoinHandle;

use homedeck_core::CancellationToken;

use crate::error::{ArchiveError, Result};
use crate::rar::POLL_INTERVAL;

const CHUNK_BYTES: usize = 64 * 1024;
/// Bounds how far the tool can run ahead of the writer, and so the memory in flight.
const CHUNKS_IN_FLIGHT: usize = 4;
const MAX_STDERR_BYTES: u64 = 4 * 1024;

pub(super) struct ToolOutput {
    tool: PathBuf,
    child: Child,
    chunks: Option<Receiver<io::Result<Vec<u8>>>>,
    pump: Option<JoinHandle<()>>,
    pending: Vec<u8>,
    consumed: usize,
    stderr: File,
    cancel: CancellationToken,
}

impl ToolOutput {
    /// Starts `tool` with `switches`, then `--`, then the archive.
    pub(super) fn spawn(
        tool: &Path,
        switches: &[&str],
        archive: &Path,
        cancel: &CancellationToken,
    ) -> Result<Self> {
        let launch = |source| ArchiveError::RarLaunch {
            tool: tool.to_path_buf(),
            source,
        };
        // A file rather than a pipe: nothing drains a second pipe while the first is
        // being read, and a full one would stall the tool forever.
        let stderr = tempfile::tempfile().map_err(launch)?;
        let arguments = switches
            .iter()
            .map(OsStr::new)
            .chain([OsStr::new("--"), archive.as_os_str()]);
        let mut command = Command::new(tool);
        command
            .args(arguments)
            // No terminal to ask on: a password prompt reads end-of-file and fails.
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::from(stderr.try_clone().map_err(launch)?));
        crate::rar::prepare_command(&mut command);
        let mut child = command.spawn().map_err(launch)?;

        let Some(mut stdout) = child.stdout.take() else {
            let _ = child.kill();
            let _ = child.wait();
            return Err(launch(io::Error::other("the tool's output is not piped")));
        };
        let (sender, receiver) = sync_channel(CHUNKS_IN_FLIGHT);
        let pump = std::thread::spawn(move || pump(&mut stdout, &sender));
        Ok(Self {
            tool: tool.to_path_buf(),
            child,
            chunks: Some(receiver),
            pump: Some(pump),
            pending: Vec::new(),
            consumed: 0,
            stderr,
            cancel: cancel.clone(),
        })
    }

    /// Waits for the tool to end, requiring that all of its output has been read and
    /// that it reports success.
    pub(super) fn finish(&mut self) -> Result<()> {
        let mut extra = [0u8; 1];
        match self.read(&mut extra) {
            Ok(0) => {}
            Ok(_) => {
                return Err(self.failure(None, "it printed more than the archive declares"));
            }
            Err(_) if self.cancel.is_cancelled() => return Err(ArchiveError::Cancelled),
            Err(error) => return Err(self.failure(None, &error.to_string())),
        }
        let status = self.wait()?;
        if status.success() {
            return Ok(());
        }
        Err(self.failure(status.code(), ""))
    }

    fn wait(&mut self) -> Result<ExitStatus> {
        loop {
            if self.cancel.is_cancelled() {
                return Err(ArchiveError::Cancelled);
            }
            match self.child.try_wait() {
                Ok(Some(status)) => return Ok(status),
                Ok(None) => std::thread::sleep(POLL_INTERVAL),
                Err(source) => {
                    return Err(ArchiveError::RarLaunch {
                        tool: self.tool.clone(),
                        source,
                    });
                }
            }
        }
    }

    fn failure(&mut self, code: Option<i32>, what: &str) -> ArchiveError {
        let mut text = Vec::new();
        let _ = self.stderr.seek(SeekFrom::Start(0));
        let _ = (&mut self.stderr)
            .take(MAX_STDERR_BYTES)
            .read_to_end(&mut text);
        let stderr = String::from_utf8_lossy(&text);
        ArchiveError::RarFailed {
            code,
            stderr: format!("{what} {}", stderr.trim()).trim().to_string(),
        }
    }
}

fn pump(stdout: &mut impl Read, sender: &SyncSender<io::Result<Vec<u8>>>) {
    loop {
        let mut chunk = vec![0u8; CHUNK_BYTES];
        let message = match stdout.read(&mut chunk) {
            Ok(0) => return,
            Ok(read) => {
                chunk.truncate(read);
                Ok(chunk)
            }
            Err(error) if error.kind() == io::ErrorKind::Interrupted => continue,
            Err(error) => Err(error),
        };
        let failed = message.is_err();
        if sender.send(message).is_err() || failed {
            return;
        }
    }
}

impl Read for ToolOutput {
    /// Waits in short steps so that cancelling takes effect while the tool is silent.
    fn read(&mut self, buffer: &mut [u8]) -> io::Result<usize> {
        while self.consumed == self.pending.len() {
            if self.cancel.is_cancelled() {
                let _ = self.child.kill();
                return Err(io::Error::other("cancelled"));
            }
            let Some(chunks) = &self.chunks else {
                return Ok(0);
            };
            match chunks.recv_timeout(POLL_INTERVAL) {
                Ok(chunk) => {
                    self.pending = chunk?;
                    self.consumed = 0;
                }
                Err(RecvTimeoutError::Timeout) => {}
                Err(RecvTimeoutError::Disconnected) => return Ok(0),
            }
        }
        let available = &self.pending[self.consumed..];
        let count = available.len().min(buffer.len());
        buffer[..count].copy_from_slice(&available[..count]);
        self.consumed += count;
        Ok(count)
    }
}

impl Drop for ToolOutput {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
        // Dropping the receiver first releases a pump blocked on a full channel.
        self.chunks = None;
        if let Some(pump) = self.pump.take() {
            let _ = pump.join();
        }
    }
}
