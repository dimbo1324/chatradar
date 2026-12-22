//! Deciding what of a process command line, or a name or location beside one, may be
//! shown. The autostart listing is the caller today.
//!
//! The shell-command redactor is the base: keyword assignments, authorization
//! headers, passwords in URLs and provider signatures. It was written for source text,
//! and a command line also carries secrets in shapes it does not parse: a value as the
//! next argument (`--password x`), Windows switches (`/pwd:x`), connection strings,
//! `user:password@host`, and bare random tokens.
//!
//! So this only has to **detect**, and then withholds every argument rather than cutting
//! the secret out. Surgery on a command line whose quoting rules differ per program is
//! how half a password survives; a hidden harmless flag costs nothing comparable.

use crate::patterns::entropy::entropy_findings;
use crate::redact::redact_shell_command;

/// What stands in for anything withheld.
pub const MASK: &str = "<REDACTED>";

/// Words that mark an argument name as holding a secret, matched anywhere in it.
const SECRET_FRAGMENTS: &[&str] = &[
    "password",
    "passwd",
    "passphrase",
    "secret",
    "token",
    "credential",
    "apikey",
    "connectionstring",
    "encodedcommand",
];

/// Matched against a whole `-`, `_` or `.` separated part of an argument name, where a
/// fragment match would catch ordinary words.
const SECRET_PARTS: &[&str] = &[
    "auth",
    "authorization",
    "cookie",
    "enc",
    "key",
    "pass",
    "pat",
    "pwd",
    "sas",
    "sig",
    "signature",
];

/// The shortest mixed-case-and-digit run, with no separator in it, read as a token.
const OPAQUE_RUN_MIN_LEN: usize = 20;
/// The same for one directory or file name, where random-looking names are common.
const OPAQUE_PATH_RUN_MIN_LEN: usize = 32;
/// The shortest undashed hex string read as key material. A dashed GUID, which autostart
/// commands are full of, is not one.
const HEX_MIN_LEN: usize = 32;

const EXECUTABLE_SUFFIX: &str = ".exe";

/// A command line as it may be shown: unchanged, or reduced to the program it starts.
pub fn redact_command_line(command: &str) -> String {
    if !command_has_secret(command) {
        return command.to_string();
    }
    match split_program(command) {
        Some((program, arguments))
            if !arguments.trim().is_empty() && !command_has_secret(program) =>
        {
            format!("{program} {MASK}")
        }
        _ => MASK.to_string(),
    }
}

/// A name or a location, which are not command lines: shown whole or not at all.
pub fn redact_label(text: &str) -> String {
    let opaque_segment = text.split(['\\', '/', ';']).any(|segment| {
        segment.len() >= OPAQUE_PATH_RUN_MIN_LEN && has_opaque_run(segment, OPAQUE_PATH_RUN_MIN_LEN)
    });
    if redact_shell_command(text) != text || has_url_userinfo(text) || opaque_segment {
        MASK.to_string()
    } else {
        text.to_string()
    }
}

fn command_has_secret(command: &str) -> bool {
    if redact_shell_command(command) != command || has_url_userinfo(command) {
        return true;
    }
    // Quotes are dropped, and the separators of connection strings, query strings and
    // inline JSON end an item, so an argument nested inside another is examined like any
    // other.
    let unquoted = command.replace(['"', '\''], "");
    let mut items = unquoted
        .split(|c: char| {
            c.is_whitespace()
                || matches!(
                    c,
                    ';' | '&' | '?' | ',' | '|' | '{' | '}' | '[' | ']' | '(' | ')'
                )
        })
        .filter(|item| !item.is_empty())
        .peekable();

    while let Some(item) = items.next() {
        let assigned = item.split_once(['=', ':']);
        match assigned {
            Some((key, value)) => {
                // The value may be the next item, as in `password: "x"`.
                if is_secret_name(key) && (!value.is_empty() || items.peek().is_some()) {
                    return true;
                }
            }
            None => {
                let value_follows = items.peek().is_some_and(|next| !next.starts_with('-'));
                if is_switch(item) && is_secret_name(item) && value_follows {
                    return true;
                }
            }
        }
        if has_user_and_password(item) || has_opaque_token(item) {
            return true;
        }
    }
    false
}

/// `-name`, `--name` or a Windows `/name`; a path starting with `/` is not one.
fn is_switch(item: &str) -> bool {
    item.starts_with('-')
        || item
            .strip_prefix('/')
            .is_some_and(|rest| !rest.contains(['/', '\\']))
}

fn is_secret_name(name: &str) -> bool {
    let name = name.trim_start_matches(['-', '/']).to_ascii_lowercase();
    if name.is_empty() || name.contains(['/', '\\']) {
        return false;
    }
    let squashed: String = name.chars().filter(char::is_ascii_alphanumeric).collect();
    SECRET_FRAGMENTS
        .iter()
        .any(|fragment| squashed.contains(fragment))
        || name
            .split(|c: char| !c.is_ascii_alphanumeric())
            .any(|part| SECRET_PARTS.contains(&part))
}

/// `scheme://anything@host`. A lone user name counts: access tokens travel that way.
fn has_url_userinfo(text: &str) -> bool {
    text.split("://").skip(1).any(|rest| {
        rest.split(|c: char| c.is_whitespace() || matches!(c, '/' | '?' | '#' | '"' | '\''))
            .next()
            .is_some_and(|authority| authority.contains('@'))
    })
}

/// The scheme-less `user:password@host` that proxy arguments accept.
fn has_user_and_password(item: &str) -> bool {
    !is_path(item)
        && item
            .rsplit_once('@')
            .is_some_and(|(userinfo, _)| userinfo.contains(':'))
}

fn is_path(item: &str) -> bool {
    item.contains('\\')
        || item.starts_with('/')
        || item.starts_with("./")
        || item.starts_with("../")
        || item.starts_with("~/")
}

fn has_opaque_token(item: &str) -> bool {
    item.split(['=', ':'])
        .filter(|piece| !is_path(piece))
        .any(|piece| has_opaque_run(piece, OPAQUE_RUN_MIN_LEN))
}

/// Whether the entropy detector flags something here that also has the shape of a key:
/// entropy alone flags names such as `stable-x86_64-pc-windows-msvc`.
fn has_opaque_run(text: &str, min_run: usize) -> bool {
    entropy_findings(text).iter().any(|found| {
        let token = &text[found.start..found.end];
        let mixed = token.contains(|c: char| c.is_ascii_uppercase())
            && token.contains(|c: char| c.is_ascii_lowercase())
            && token.contains(|c: char| c.is_ascii_digit());
        let longest_run = token
            .split(|c: char| !c.is_ascii_alphanumeric())
            .map(str::len)
            .max()
            .unwrap_or(0);
        let hex_key = token.len() >= HEX_MIN_LEN && token.chars().all(|c| c.is_ascii_hexdigit());
        (mixed && longest_run >= min_run) || hex_key
    })
}

/// The program a command line starts, and everything after it.
fn split_program(command: &str) -> Option<(&str, &str)> {
    let command = command.trim_start();
    if let Some(quoted) = command.strip_prefix('"') {
        let end = quoted.find('"')? + 2;
        return Some(command.split_at(end));
    }
    // An unquoted Windows path may hold spaces; the program ends with its extension.
    let lowered = command.to_ascii_lowercase();
    let after_extension = lowered
        .match_indices(EXECUTABLE_SUFFIX)
        .map(|(at, suffix)| at + suffix.len())
        .find(|&end| {
            lowered[end..]
                .chars()
                .next()
                .is_some_and(char::is_whitespace)
        });
    let end = match after_extension {
        Some(end) => end,
        None => command.find(char::is_whitespace)?,
    };
    Some(command.split_at(end))
}
