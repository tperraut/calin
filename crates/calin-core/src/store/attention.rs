//! Why a session needs the user, or what it does (`Session::attention`),
//! from what the index holds: its status, the reason it waits, and its open
//! questions and permission requests.

use calin_proto::{Attention, SessionStatus};

/// The reason of `waiting` while a permission request is open.
pub(crate) const WAITING_FOR_PERMISSION: &str = "permission";
/// The reason of `waiting` once an agent asked the user a question.
pub(crate) const WAITING_FOR_ANSWER: &str = "question";
/// The reason of `waiting` at a workflow gate.
pub(crate) const WAITING_AT_GATE: &str = "gate";
/// The reason of `waiting` for a plan's allowance to reset (integrations
/// spec, section 1).
pub(crate) const WAITING_FOR_RESET: &str = "limit";

/// What a session has open for the user.
#[derive(Clone, Copy, Debug, Default)]
pub(crate) struct Open {
    pub question: bool,
    pub permission: bool,
}

/// The session's own attention. What is open wins over the reason the
/// session gave when it started waiting: it may have asked for permission
/// first and a question second.
pub(crate) fn own(status: SessionStatus, wait_reason: Option<&str>, open: Open) -> Attention {
    match status {
        SessionStatus::Queued | SessionStatus::Preparing | SessionStatus::Running => {
            Attention::Working
        }
        SessionStatus::Waiting if open.question => Attention::Question,
        SessionStatus::Waiting if open.permission => Attention::Permission,
        SessionStatus::Waiting => match wait_reason {
            Some(WAITING_FOR_RESET) => Attention::Limit,
            Some(WAITING_FOR_PERMISSION) => Attention::Permission,
            _ => Attention::Question,
        },
        SessionStatus::Review | SessionStatus::Shipping => Attention::Review,
        SessionStatus::Done => Attention::Done,
        SessionStatus::Failed => Attention::Error,
        SessionStatus::Cancelled => Attention::Stopped,
    }
}

/// How urgent a wait on the user is; `None` for what does not wait on them.
fn urgency(attention: Attention) -> Option<u8> {
    match attention {
        Attention::Question => Some(3),
        Attention::Permission => Some(2),
        Attention::Limit => Some(1),
        _ => None,
    }
}

/// A root session's attention over its team: the most urgent wait on the
/// user anywhere in it, else the root's failure, else working while any
/// member works, else the root's own. A child's own end (review, failure)
/// goes to the agent that dispatched it, not to the user.
pub(crate) fn team(root: Attention, children: impl IntoIterator<Item = Attention>) -> Attention {
    let children: Vec<Attention> = children.into_iter().collect();
    let waits = std::iter::once(root)
        .chain(children.iter().copied())
        .filter_map(|attention| urgency(attention).map(|rank| (rank, attention)))
        .max_by_key(|(rank, _)| *rank);
    if let Some((_, attention)) = waits {
        return attention;
    }
    if root == Attention::Error {
        return root;
    }
    if children.contains(&Attention::Working) {
        return Attention::Working;
    }
    root
}

#[cfg(test)]
mod tests {
    use super::*;

    const NOTHING: Open = Open {
        question: false,
        permission: false,
    };

    #[test]
    fn each_status_and_reason_has_its_attention() {
        use SessionStatus as S;
        let cases = [
            (S::Queued, None, Attention::Working),
            (S::Preparing, None, Attention::Working),
            (S::Running, None, Attention::Working),
            (S::Waiting, Some("limit"), Attention::Limit),
            (S::Waiting, Some("permission"), Attention::Permission),
            (S::Waiting, Some("question"), Attention::Question),
            (S::Waiting, Some("gate"), Attention::Question),
            (S::Review, None, Attention::Review),
            (S::Shipping, None, Attention::Review),
            (S::Done, None, Attention::Done),
            (S::Failed, None, Attention::Error),
            (S::Cancelled, None, Attention::Stopped),
        ];
        for (status, reason, expected) in cases {
            assert_eq!(
                own(status, reason, NOTHING),
                expected,
                "{status:?} {reason:?}"
            );
        }
    }

    #[test]
    fn what_is_open_wins_over_the_first_reason() {
        let question = Open {
            question: true,
            permission: true,
        };
        let permission = Open {
            question: false,
            permission: true,
        };
        let waiting = SessionStatus::Waiting;
        assert_eq!(
            own(waiting, Some("permission"), question),
            Attention::Question
        );
        assert_eq!(
            own(waiting, Some("question"), permission),
            Attention::Permission
        );
    }

    #[test]
    fn a_team_shows_the_most_urgent_wait_then_work() {
        use Attention as A;
        assert_eq!(team(A::Review, [A::Working, A::Permission]), A::Permission);
        assert_eq!(team(A::Limit, [A::Question]), A::Question);
        assert_eq!(team(A::Review, [A::Working, A::Done]), A::Working);
        assert_eq!(team(A::Error, [A::Working]), A::Error);
        // A child's own end is its parent's business.
        assert_eq!(team(A::Working, [A::Error]), A::Working);
        assert_eq!(team(A::Review, [A::Error, A::Review]), A::Review);
        assert_eq!(team(A::Done, []), A::Done);
    }
}
