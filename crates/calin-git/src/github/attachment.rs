use std::process::Stdio;

use super::GitHub;

const MAX_BODY: usize = 10 * 1024 * 1024;
const MAX_HEADERS: usize = 64 * 1024;

#[derive(Clone, PartialEq, Eq, Hash)]
pub struct AttachmentId(String);

impl AttachmentId {
    pub fn parse(id: &str) -> Option<Self> {
        let valid = id.len() == 36
            && id.bytes().enumerate().all(|(i, b)| match i {
                8 | 13 | 18 | 23 => b == b'-',
                _ => b.is_ascii_hexdigit(),
            });
        valid.then(|| Self(id.to_ascii_lowercase()))
    }
}

impl GitHub {
    pub fn attachment(&self, id: &AttachmentId) -> Option<Vec<u8>> {
        let url = format!("https://github.com/user-attachments/assets/{}", id.0);
        let mut command = self.command(None, &["api", "--include", &url], false);
        command.stderr(Stdio::null());
        let ran = self
            .run_bytes(&mut command, None, (MAX_HEADERS + MAX_BODY + 1) as u64)
            .ok()?;
        if !ran.status.success() {
            return None;
        }
        attachment_body(ran.stdout)
    }
}

fn attachment_body(mut bytes: Vec<u8>) -> Option<Vec<u8>> {
    let prefix = &bytes[..bytes.len().min(MAX_HEADERS)];
    let start = prefix.windows(4).position(|w| w == b"\r\n\r\n")? + 4;
    let headers = std::str::from_utf8(&prefix[..start]).ok()?;
    let status = headers.strip_prefix("HTTP/")?.lines().next()?;
    if status.split_ascii_whitespace().nth(1)? != "200" || bytes.len() - start > MAX_BODY {
        return None;
    }
    bytes.drain(..start);
    Some(bytes)
}
