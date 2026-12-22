//! The property list keys a launchd job definition needs, read from the XML form here
//! and from the binary form by `bplist`.

use super::bplist;

/// The values this crate reads; anything it has no use for is `Other`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub(crate) enum Value {
    String(String),
    Boolean(bool),
    Array(Vec<Value>),
    Dictionary(Vec<(String, Value)>),
    Other,
}

#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub(crate) struct LaunchJob {
    pub(crate) label: Option<String>,
    pub(crate) command: String,
    /// The definition's own `Disabled` key. `launchctl` can override it elsewhere.
    pub(crate) disabled: bool,
}

/// Deeper nesting than any real job definition; bounds recursion on hostile input.
pub(crate) const MAX_DEPTH: u32 = 32;

pub(crate) fn parse_job(content: &[u8]) -> Option<LaunchJob> {
    let root = if content.starts_with(bplist::MAGIC) {
        bplist::parse(content)?
    } else {
        parse_xml(std::str::from_utf8(content).ok()?)?
    };
    let Value::Dictionary(pairs) = root else {
        return None;
    };
    let mut job = LaunchJob::default();
    let mut program = None;
    let mut arguments = Vec::new();
    for (key, value) in pairs {
        match (key.as_str(), value) {
            ("Label", Value::String(label)) => job.label = Some(label),
            ("Program", Value::String(path)) => program = Some(path),
            ("ProgramArguments", Value::Array(items)) => {
                arguments = items
                    .into_iter()
                    .filter_map(|item| match item {
                        Value::String(text) => Some(text),
                        _ => None,
                    })
                    .collect();
            }
            ("Disabled", Value::Boolean(disabled)) => job.disabled = disabled,
            _ => {}
        }
    }
    // With both keys present, `Program` is what runs and the first argument is only the
    // name the process is given.
    if let Some(program) = program {
        match arguments.first_mut() {
            Some(first) => *first = program,
            None => arguments.push(program),
        }
    }
    job.command = arguments.join(" ");
    Some(job)
}

enum Token<'a> {
    Open(&'a str),
    Close(&'a str),
    Empty(&'a str),
}

struct Xml<'a> {
    rest: &'a str,
}

impl<'a> Xml<'a> {
    /// The next element tag and the text before it; declarations and comments are
    /// skipped.
    fn next(&mut self) -> Option<(&'a str, Token<'a>)> {
        loop {
            let rest = self.rest;
            let start = rest.find('<')?;
            let text = &rest[..start];
            let tag = &rest[start + 1..];
            if let Some(comment) = tag.strip_prefix("!--") {
                self.rest = &comment[comment.find("-->")? + 3..];
                continue;
            }
            let end = tag.find('>')?;
            let body = &tag[..end];
            self.rest = &tag[end + 1..];
            if body.starts_with('?') || body.starts_with('!') {
                continue;
            }
            let token = if let Some(name) = body.strip_prefix('/') {
                Token::Close(name.trim())
            } else if let Some(name) = body.strip_suffix('/') {
                Token::Empty(element_name(name))
            } else {
                Token::Open(element_name(body))
            };
            return Some((text, token));
        }
    }

    /// The text content of an element that has just been opened.
    fn text(&mut self, name: &str) -> Option<String> {
        match self.next()? {
            (text, Token::Close(closed)) if closed == name => Some(unescape(text)),
            _ => None,
        }
    }

    /// The value introduced by `token`.
    fn value(&mut self, token: Token<'a>, depth: u32) -> Option<Value> {
        if depth > MAX_DEPTH {
            return None;
        }
        match token {
            Token::Close(_) => None,
            Token::Empty(name) => Some(match name {
                "true" => Value::Boolean(true),
                "false" => Value::Boolean(false),
                "string" => Value::String(String::new()),
                "array" => Value::Array(Vec::new()),
                "dict" => Value::Dictionary(Vec::new()),
                _ => Value::Other,
            }),
            Token::Open("string") => self.text("string").map(Value::String),
            Token::Open(name @ ("true" | "false")) => {
                self.text(name)?;
                Some(Value::Boolean(name == "true"))
            }
            Token::Open("array") => {
                let mut items = Vec::new();
                loop {
                    match self.next()?.1 {
                        Token::Close("array") => return Some(Value::Array(items)),
                        token => items.push(self.value(token, depth + 1)?),
                    }
                }
            }
            Token::Open("dict") => {
                let mut pairs = Vec::new();
                loop {
                    match self.next()?.1 {
                        Token::Close("dict") => return Some(Value::Dictionary(pairs)),
                        Token::Open("key") => {
                            let key = self.text("key")?;
                            let token = self.next()?.1;
                            pairs.push((key, self.value(token, depth + 1)?));
                        }
                        _ => return None,
                    }
                }
            }
            Token::Open(name) => {
                self.text(name)?;
                Some(Value::Other)
            }
        }
    }
}

fn element_name(body: &str) -> &str {
    body.split_whitespace().next().unwrap_or_default()
}

fn parse_xml(text: &str) -> Option<Value> {
    let mut xml = Xml { rest: text };
    loop {
        match xml.next()?.1 {
            Token::Open("plist") => {}
            token => return xml.value(token, 0),
        }
    }
}

fn entity(name: &str) -> Option<char> {
    match name {
        "amp" => Some('&'),
        "lt" => Some('<'),
        "gt" => Some('>'),
        "quot" => Some('"'),
        "apos" => Some('\''),
        _ => {
            let number = name.strip_prefix('#')?;
            let code = match number.strip_prefix(['x', 'X']) {
                Some(hex) => u32::from_str_radix(hex, 16).ok()?,
                None => number.parse().ok()?,
            };
            char::from_u32(code)
        }
    }
}

/// Predefined and numeric entities; anything else is left as written.
fn unescape(text: &str) -> String {
    let mut output = String::with_capacity(text.len());
    let mut rest = text;
    while let Some(start) = rest.find('&') {
        output.push_str(&rest[..start]);
        rest = &rest[start..];
        let decoded = rest
            .find(';')
            .and_then(|end| Some((entity(&rest[1..end])?, end)));
        match decoded {
            Some((character, end)) => {
                output.push(character);
                rest = &rest[end + 1..];
            }
            None => {
                output.push('&');
                rest = &rest[1..];
            }
        }
    }
    output.push_str(rest);
    output
}

#[cfg(test)]
mod tests {
    use super::*;

    const AGENT: &str = r#"<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<!-- <key>Label</key><string>commented out</string> -->
<dict>
    <key>Label</key>
    <string>com.example.sync</string>
    <key>EnvironmentVariables</key>
    <dict><key>Disabled</key><true/></dict>
    <key>ProgramArguments</key>
    <array>
        <string>/usr/local/bin/sync</string>
        <string>--filter=a&amp;b &lt;c&gt; &#65;&#x42;</string>
    </array>
    <key>StartInterval</key>
    <integer>300</integer>
    <key>RunAtLoad</key>
    <true/>
</dict>
</plist>
"#;

    #[test]
    fn a_job_yields_its_label_and_command() {
        let job = parse_job(AGENT.as_bytes()).unwrap();
        assert_eq!(job.label.as_deref(), Some("com.example.sync"));
        assert_eq!(job.command, "/usr/local/bin/sync --filter=a&b <c> AB");
        assert!(!job.disabled, "a nested Disabled key is not the job's");
    }

    #[test]
    fn program_replaces_the_first_argument() {
        let text = "<plist><dict><key>Program</key><string>/bin/real</string>\
                    <key>ProgramArguments</key><array><string>alias</string>\
                    <string>-x</string></array><key>Disabled</key><true/></dict></plist>";
        let job = parse_job(text.as_bytes()).unwrap();
        assert_eq!(job.command, "/bin/real -x");
        assert!(job.disabled);
        assert_eq!(job.label, None);
    }

    #[test]
    fn program_alone_is_the_command_and_empty_elements_are_accepted() {
        let text = "<dict><key>Program</key><string>/bin/only</string><key>E</key><array/>\
                    <key>S</key><string/><key>Disabled</key><false/></dict>";
        let job = parse_job(text.as_bytes()).unwrap();
        assert_eq!(job.command, "/bin/only");
        assert!(!job.disabled);
    }

    #[test]
    fn unknown_entities_are_left_alone() {
        assert_eq!(unescape("a & b &nope; &#zz; &"), "a & b &nope; &#zz; &");
    }

    #[test]
    fn malformed_documents_are_rejected() {
        for text in [
            "",
            "plain text",
            "<plist></plist>",
            "<array><string>x</string></array>",
            "<dict><key>Label</key></dict>",
            "<dict><key>Label</key><string>x</dict>",
            "<dict><string>no key</string></dict>",
            "<!-- unterminated",
        ] {
            assert_eq!(parse_job(text.as_bytes()), None, "{text}");
        }
        assert_eq!(parse_job(&[0xFF, 0xFE, 0x00]), None);
    }

    #[test]
    fn deep_nesting_is_refused_instead_of_overflowing() {
        let text = format!("<dict><key>a</key>{}", "<array>".repeat(100_000));
        assert_eq!(parse_job(text.as_bytes()), None);
    }
}
