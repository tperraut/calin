use super::*;
use crate::clock::ManualClock;

const NOW: u64 = 1_800_000_000;

fn clock() -> Arc<ManualClock> {
    Arc::new(ManualClock::new(NOW))
}

fn browser(id: &str) -> Holder {
    Holder(format!("browser:{id}"))
}

#[test]
fn a_token_is_good_once_for_its_holder_and_its_action() {
    let confirmations = Confirmations::new(clock());
    let alice = Holder::session("a");
    let issued = confirmations
        .issue(alice.clone(), "merge 5".to_owned())
        .unwrap();
    assert!(has_token_shape(&issued.token));
    assert_eq!(issued.expires_at, NOW + CONFIRMATION_LIFETIME_SECS);
    assert_eq!(
        confirmations.redeem(Some(&issued.token), &alice, "merge 5"),
        Ok(())
    );
    // Used up.
    assert_eq!(
        confirmations.redeem(Some(&issued.token), &alice, "merge 5"),
        Err(Refusal::Unknown)
    );
}

#[test]
fn every_refusal_of_a_token() {
    let clock = clock();
    let confirmations = Confirmations::new(clock.clone());
    let alice = Holder::session("a");
    let issue = || {
        confirmations
            .issue(alice.clone(), "merge 5".to_owned())
            .unwrap()
            .token
    };
    assert_eq!(
        confirmations.redeem(None, &alice, "merge 5"),
        Err(Refusal::Missing)
    );
    for junk in ["", "x", &"A".repeat(43), &format!("{}=", "A".repeat(42))] {
        assert_eq!(
            confirmations.redeem(Some(junk), &alice, "merge 5"),
            Err(Refusal::Unknown),
            "{junk:?}"
        );
    }
    // Another browser, another action: refused, and the token is spent.
    let token = issue();
    assert_eq!(
        confirmations.redeem(Some(&token), &Holder::session("b"), "merge 5"),
        Err(Refusal::OtherHolder)
    );
    assert_eq!(
        confirmations.redeem(Some(&token), &alice, "merge 5"),
        Err(Refusal::Unknown)
    );
    let token = issue();
    assert_eq!(
        confirmations.redeem(Some(&token), &alice, "merge 6"),
        Err(Refusal::OtherAction)
    );
    assert_eq!(
        confirmations.redeem(Some(&token), &alice, "merge 5"),
        Err(Refusal::Unknown)
    );
    // A session and a paired browser are not the same holder.
    let token = issue();
    assert_eq!(
        confirmations.redeem(Some(&token), &browser("a"), "merge 5"),
        Err(Refusal::OtherHolder)
    );
    // Good until the last second of its lifetime, not after.
    let token = issue();
    clock.advance(CONFIRMATION_LIFETIME_SECS - 1);
    assert_eq!(
        confirmations.redeem(Some(&token), &alice, "merge 5"),
        Ok(())
    );
    let token = issue();
    clock.advance(CONFIRMATION_LIFETIME_SECS);
    assert_eq!(
        confirmations.redeem(Some(&token), &alice, "merge 5"),
        Err(Refusal::Expired)
    );
}

#[test]
fn at_most_so_many_tokens_are_kept_and_the_oldest_goes() {
    let clock = clock();
    let confirmations = Confirmations::new(clock.clone());
    // One holder each, so that only the total limit applies.
    let holder = |i: usize| Holder::session(&i.to_string());
    let tokens: Vec<String> = (0..=MAX_TOKENS)
        .map(|i| {
            confirmations
                .issue(holder(i), "x".to_owned())
                .unwrap()
                .token
        })
        .collect();
    assert_eq!(lock(&confirmations.pending).len(), MAX_TOKENS);
    assert_eq!(
        confirmations.redeem(Some(&tokens[0]), &holder(0), "x"),
        Err(Refusal::Unknown)
    );
    assert_eq!(
        confirmations.redeem(Some(&tokens[1]), &holder(1), "x"),
        Ok(())
    );
    // Expired tokens are dropped when the next is issued.
    clock.advance(CONFIRMATION_LIFETIME_SECS);
    confirmations.issue(holder(0), "x".to_owned()).unwrap();
    assert_eq!(lock(&confirmations.pending).len(), 1);
}

fn forged(cookie: char, key: char) -> BrowserSecret {
    BrowserSecret {
        cookie: cookie.to_string().repeat(43),
        key: key.to_string().repeat(43),
    }
}

#[test]
fn one_holder_cannot_push_out_the_tokens_of_another() {
    let confirmations = Confirmations::new(clock());
    let (alice, bob) = (Holder::session("a"), Holder::session("b"));
    let bobs = confirmations.issue(bob.clone(), "x".to_owned()).unwrap();
    let alices: Vec<String> = (0..=MAX_TOKENS_PER_HOLDER)
        .map(|_| {
            confirmations
                .issue(alice.clone(), "x".to_owned())
                .unwrap()
                .token
        })
        .collect();
    assert_eq!(confirmations.redeem(Some(&bobs.token), &bob, "x"), Ok(()));
    // Alice's oldest went to make room for her newest.
    assert_eq!(
        confirmations.redeem(Some(&alices[0]), &alice, "x"),
        Err(Refusal::Unknown)
    );
    assert_eq!(confirmations.redeem(Some(&alices[1]), &alice, "x"), Ok(()));
}

#[test]
fn the_secret_is_an_http_only_strict_cookie_and_a_key_the_page_keeps() {
    let secret = forged('A', 'K');
    assert_eq!(
        secret.set_cookie(),
        format!(
            "calin_browser={}; Path=/api; Max-Age=34560000; HttpOnly; SameSite=Strict",
            "A".repeat(43)
        )
    );
    assert_eq!(secret.key(), "K".repeat(43));
    let key = "K".repeat(43);
    let cookie = format!("other=1; calin_browser={}", "A".repeat(43));
    assert_eq!(
        BrowserSecret::from_request([cookie.as_str()], Some(&key)),
        Some(secret)
    );
    // The cookie alone, as a server on another port of this host gets it: nobody.
    assert_eq!(BrowserSecret::from_request([cookie.as_str()], None), None);
    for bad_key in ["", "short", &format!("{key}="), &format!("{key}A")] {
        assert_eq!(
            BrowserSecret::from_request([cookie.as_str()], Some(bad_key)),
            None,
            "{bad_key}"
        );
    }
    for header in [
        "calin_browser=short",
        "calin_browser=",
        "calin_browserx=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
        "",
    ] {
        assert_eq!(
            BrowserSecret::from_request([header], Some(&key)),
            None,
            "{header}"
        );
    }
    // Two different cookies: neither.
    let two = format!(
        "calin_browser={}; calin_browser={}",
        "A".repeat(43),
        "B".repeat(43)
    );
    assert_eq!(
        BrowserSecret::from_request([two.as_str()], Some(&key)),
        None
    );
}

#[test]
fn a_browser_that_may_not_be_first_needs_a_code_even_on_a_fresh_home() {
    let paired = PairedBrowsers::in_memory(clock());
    // Nothing paired, and still no: without a code, or with any code.
    assert_eq!(
        paired.pair_with_code(None, None).unwrap_err(),
        Refusal::CodeRequired
    );
    assert_eq!(
        paired.pair_with_code(Some("ABCDEFGH"), None).unwrap_err(),
        Refusal::WrongCode
    );
    assert!(paired.none_paired());
    // The first browser pairs where it may; a code it makes pairs the other.
    let first = paired.pair(None, None).unwrap();
    assert_eq!(
        paired.pair_with_code(None, None).unwrap_err(),
        Refusal::CodeRequired
    );
    let code = paired.new_code(Some(&first)).unwrap();
    let second = paired
        .pair_with_code(Some(&code.code), Some("Phone"))
        .unwrap();
    assert!(paired.holder(Some(&second)).is_some());
    let listed = paired.list(None);
    assert_eq!(listed[1].paired_with, Some(PairedWith::Code));
}

#[test]
fn the_cookie_half_is_secure_only_when_asked() {
    let secret = PairedBrowsers::in_memory(clock()).pair(None, None).unwrap();
    assert!(!secret.set_cookie().contains("Secure"));
    let secure = secret.set_secure_cookie();
    assert!(secure.starts_with(&secret.set_cookie()), "{secure}");
    assert!(secure.ends_with("; Secure"), "{secure}");
}

#[test]
fn the_first_browser_pairs_and_the_next_needs_a_code() {
    let paired = PairedBrowsers::in_memory(clock());
    assert!(paired.none_paired());
    assert_eq!(paired.holder(None), None);
    let first = paired.pair(None, None).unwrap();
    assert!(!paired.none_paired());
    let holder = paired.holder(Some(&first)).unwrap();
    assert_eq!(paired.holder(Some(&first)), Some(holder.clone()));

    // A second browser without a code, or with a wrong one: no.
    assert_eq!(paired.pair(None, None).unwrap_err(), Refusal::AlreadyPaired);
    assert_eq!(
        paired.pair(Some("ABCDEFGH"), None).unwrap_err(),
        Refusal::WrongCode
    );
    // A secret the server never issued is nobody, nor half of one.
    assert_eq!(paired.holder(Some(&forged('A', 'K'))), None);
    let cookie_only = BrowserSecret {
        key: "K".repeat(43),
        ..first.clone()
    };
    assert_eq!(paired.holder(Some(&cookie_only)), None);
    let key_only = BrowserSecret {
        cookie: "A".repeat(43),
        ..first.clone()
    };
    assert_eq!(paired.holder(Some(&key_only)), None);
    // Only a paired browser gets a code.
    assert_eq!(paired.new_code(None).unwrap_err(), Refusal::NotPaired);
    assert_eq!(
        paired.new_code(Some(&forged('A', 'K'))).unwrap_err(),
        Refusal::NotPaired
    );
    let code = paired.new_code(Some(&first)).unwrap();
    assert_eq!(code.code.len(), CODE_CHARS);
    assert!(code.code.bytes().all(|b| CODE_ALPHABET.contains(&b)));
    assert_eq!(code.expires_at, NOW + PAIRING_CODE_LIFETIME_SECS);
    // Typed with spaces, a dash, in lower case.
    let typed = format!(" {}-{} ", code.code[..4].to_lowercase(), &code.code[4..]);
    let second = paired.pair(Some(&typed), None).unwrap();
    let other = paired.holder(Some(&second)).unwrap();
    assert_ne!(other, holder);
    // A code works once.
    assert_eq!(
        paired.pair(Some(&code.code), None).unwrap_err(),
        Refusal::WrongCode
    );
}

#[test]
fn a_code_expires_and_wrong_codes_end_every_open_code() {
    let clock = clock();
    let paired = PairedBrowsers::in_memory(clock.clone());
    let first = paired.pair(None, None).unwrap();
    let late = paired.new_code(Some(&first)).unwrap();
    clock.advance(PAIRING_CODE_LIFETIME_SECS);
    assert_eq!(
        paired.pair(Some(&late.code), None).unwrap_err(),
        Refusal::WrongCode
    );

    let paired = PairedBrowsers::in_memory(clock);
    let first = paired.pair(None, None).unwrap();
    let code = paired.new_code(Some(&first)).unwrap();
    for _ in 0..MAX_CODE_FAILURES {
        assert_eq!(
            paired.pair(Some("WRONGWRO"), None).unwrap_err(),
            Refusal::WrongCode
        );
    }
    assert_eq!(
        paired.pair(Some(&code.code), None).unwrap_err(),
        Refusal::WrongCode
    );
    // That last try counted too; one right code resets the count.
    let code = paired.new_code(Some(&first)).unwrap();
    paired.pair(Some(&code.code), None).unwrap();
    let code = paired.new_code(Some(&first)).unwrap();
    for _ in 0..MAX_CODE_FAILURES - 1 {
        paired.pair(Some("WRONGWRO"), None).unwrap_err();
    }
    paired.pair(Some(&code.code), None).unwrap();
    let code = paired.new_code(Some(&first)).unwrap();
    paired.pair(Some("WRONGWRO"), None).unwrap_err();
    paired.pair(Some(&code.code), None).unwrap();
}

#[test]
fn a_new_code_ends_the_codes_the_same_browser_asked_for_before() {
    let paired = PairedBrowsers::in_memory(clock());
    let first = paired.pair(None, None).unwrap();
    let code = paired.new_code(Some(&first)).unwrap();
    let second = paired.pair(Some(&code.code), None).unwrap();
    // A code shown on a screen, then replaced: the old one is dead at once.
    let shown = paired.new_code(Some(&first)).unwrap();
    let replacing = paired.new_code(Some(&first)).unwrap();
    // Another browser's code is its own, and stays open.
    let others = paired.new_code(Some(&second)).unwrap();
    let _ = paired.new_code(Some(&first)).unwrap();
    assert_eq!(
        paired.pair(Some(&shown.code), None).unwrap_err(),
        Refusal::WrongCode
    );
    assert_eq!(
        paired.pair(Some(&replacing.code), None).unwrap_err(),
        Refusal::WrongCode
    );
    paired.pair(Some(&others.code), None).unwrap();
}

#[test]
fn at_most_so_many_codes_are_open_and_so_many_browsers_paired() {
    let paired = PairedBrowsers::in_memory(clock());
    let first = paired.pair(None, None).unwrap();
    // Each paired browser has one code open, so it takes several to fill the list.
    let mut askers = vec![first.clone()];
    while askers.len() <= MAX_CODES {
        let code = paired.new_code(Some(&first)).unwrap();
        askers.push(paired.pair(Some(&code.code), None).unwrap());
    }
    let codes: Vec<IssuedCode> = askers
        .iter()
        .map(|asker| paired.new_code(Some(asker)).unwrap())
        .collect();
    assert_eq!(codes.len(), MAX_CODES + 1);
    assert_eq!(
        paired.pair(Some(&codes[0].code), None).unwrap_err(),
        Refusal::WrongCode
    );
    paired.pair(Some(&codes[1].code), None).unwrap();
    while lock(&paired.state).browsers.len() < MAX_BROWSERS {
        let code = paired.new_code(Some(&first)).unwrap();
        paired.pair(Some(&code.code), None).unwrap();
    }
    let code = paired.new_code(Some(&first)).unwrap();
    assert_eq!(
        paired.pair(Some(&code.code), None).unwrap_err(),
        Refusal::TooManyBrowsers
    );
}

#[test]
fn the_file_keeps_hashes_and_survives_a_restart() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("browsers.json");
    let (paired, loaded) = PairedBrowsers::open(path.clone(), clock());
    assert_eq!(loaded, BrowsersLoaded::Absent);
    let secret = paired.pair(None, None).unwrap();
    let text = std::fs::read_to_string(&path).unwrap();
    assert!(!text.contains(&secret.cookie), "the file holds the cookie");
    assert!(!text.contains(&secret.key), "the file holds the key");
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt as _;
        let mode = std::fs::metadata(&path).unwrap().permissions().mode();
        assert_eq!(mode & 0o777, 0o600);
    }

    let (again, loaded) = PairedBrowsers::open(path.clone(), clock());
    assert_eq!(loaded, BrowsersLoaded::Read { browsers: 1 });
    assert!(again.holder(Some(&secret)).is_some());
    assert_eq!(again.pair(None, None).unwrap_err(), Refusal::AlreadyPaired);
}

#[test]
fn a_corrupt_file_pairs_nobody_until_it_is_fixed_or_deleted() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("browsers.json");
    for content in [
        "not json",
        "[]",
        r#"{"browsers": [{"id": "a", "hash": "short", "paired_at": 1}]}"#,
        r#"{"browsers": [{"id": "", "hash": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "paired_at": 1}]}"#,
        // One id twice: revoking it would leave the other entry paired.
        r#"{"browsers": [{"id": "a", "hash": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "paired_at": 1},
            {"id": "a", "hash": "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA", "paired_at": 2}]}"#,
    ] {
        std::fs::write(&path, content).unwrap();
        let (paired, loaded) = PairedBrowsers::open(path.clone(), clock());
        assert_eq!(loaded, BrowsersLoaded::Corrupt, "{content}");
        assert!(!paired.none_paired());
        assert_eq!(paired.pair(None, None).unwrap_err(), Refusal::Locked);
        // Nothing was written over it.
        assert_eq!(std::fs::read_to_string(&path).unwrap(), content);
    }
    // A directory where the file should be: unreadable.
    let blocked = dir.path().join("dir");
    std::fs::create_dir(&blocked).unwrap();
    let (_, loaded) = PairedBrowsers::open(blocked.clone(), clock());
    assert_eq!(loaded, BrowsersLoaded::Corrupt);
    let (paired, _) = PairedBrowsers::open(blocked, clock());
    assert_eq!(paired.pair(None, None).unwrap_err(), Refusal::Locked);
    // And a pairing that cannot be saved is not made.
    let (paired, _) = PairedBrowsers::open(dir.path().join("no/such/dir/b.json"), clock());
    assert_eq!(paired.pair(None, None).unwrap_err(), Refusal::NotSaved);
    assert!(paired.none_paired());
}

#[test]
fn nothing_secret_shows_in_debug() {
    assert_eq!(format!("{:?}", forged('A', 'K')), "BrowserSecret(REDACTED)");
    let holder = Holder::session("abc");
    assert_eq!(format!("{holder:?}"), "Holder(REDACTED)");
    let issued = IssuedToken {
        token: "t".to_owned(),
        expires_at: 1,
    };
    assert_eq!(format!("{issued:?}"), "IssuedToken(REDACTED)");
}

#[test]
fn after_wrong_codes_end_the_open_ones_the_count_starts_again_from_nothing() {
    let paired = PairedBrowsers::in_memory(clock());
    let first = paired.pair(None, None).unwrap();
    for _ in 0..MAX_CODE_FAILURES {
        paired.pair(Some("WRONGWRO"), None).unwrap_err();
    }
    // A fresh count: as many wrong tries as before less one leave a new code open.
    let code = paired.new_code(Some(&first)).unwrap();
    for _ in 0..MAX_CODE_FAILURES - 1 {
        paired.pair(Some("WRONGWRO"), None).unwrap_err();
    }
    paired.pair(Some(&code.code), None).unwrap();
}

/// Pairs a second browser through a code of `first`'s.
fn pair_another(
    paired: &PairedBrowsers,
    first: &BrowserSecret,
    agent: Option<&str>,
) -> BrowserSecret {
    let code = paired.new_code(Some(first)).unwrap();
    paired.pair(Some(&code.code), agent).unwrap()
}

#[test]
fn the_list_says_how_each_browser_paired_and_which_one_asks() {
    let clock = clock();
    let paired = PairedBrowsers::in_memory(clock.clone());
    let first = paired.pair(None, Some("  Firefox/140\u{7}  ")).unwrap();
    clock.advance(600);
    let second = pair_another(&paired, &first, Some(""));
    let asking = paired.holder(Some(&second)).unwrap();
    let listed = paired.list(Some(&asking));
    assert_eq!(listed.len(), 2);
    // The asking browser first, then in the order they paired.
    let (current, other) = (&listed[0], &listed[1]);
    assert!(current.current && !other.current);
    assert_eq!(current.paired_with, Some(PairedWith::Code));
    assert_eq!(current.paired_at, NOW + 600);
    assert_eq!(current.user_agent, None, "an empty user agent is none");
    assert_eq!(other.paired_with, Some(PairedWith::First));
    assert_eq!(other.paired_at, NOW);
    assert_eq!(other.user_agent.as_deref(), Some("Firefox/140"));
    // A long one is cut.
    let long = pair_another(&paired, &first, Some(&"x".repeat(1000)));
    let holder = paired.holder(Some(&long)).unwrap();
    let mine = paired.list(Some(&holder)).remove(0);
    assert_eq!(
        mine.user_agent.unwrap().chars().count(),
        MAX_USER_AGENT_CHARS
    );
    // Nobody asking: nobody current.
    assert!(paired.list(None).iter().all(|browser| !browser.current));
}

#[test]
fn last_seen_moves_by_the_minute_and_reaches_the_file_on_flush() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("browsers.json");
    let clock = clock();
    let (paired, _) = PairedBrowsers::open(path.clone(), clock.clone());
    let first = paired.pair(None, None).unwrap();
    let seen = |paired: &PairedBrowsers| paired.list(None)[0].last_seen;
    assert_eq!(seen(&paired), Some(NOW));
    clock.advance(SEEN_STEP_SECS - 1);
    paired.holder(Some(&first)).unwrap();
    assert_eq!(seen(&paired), Some(NOW), "less than a step");
    clock.advance(1);
    paired.holder(Some(&first)).unwrap();
    assert_eq!(seen(&paired), Some(NOW + SEEN_STEP_SECS));
    // A clock that stepped back moves it back too.
    clock.set(NOW - 10);
    paired.holder(Some(&first)).unwrap();
    assert_eq!(seen(&paired), Some(NOW - 10));
    // Not written on every request; written on flush.
    let (before, _) = PairedBrowsers::open(path.clone(), clock.clone());
    assert_eq!(seen(&before), Some(NOW));
    paired.flush().unwrap();
    let (after, _) = PairedBrowsers::open(path, clock);
    assert_eq!(seen(&after), Some(NOW - 10));
}

#[test]
fn a_revoked_browser_is_nobody_at_once_and_its_codes_end() {
    let paired = PairedBrowsers::in_memory(clock());
    let first = paired.pair(None, None).unwrap();
    let second = pair_another(&paired, &first, None);
    let second_holder = paired.holder(Some(&second)).unwrap();
    let first_holder = paired.holder(Some(&first)).unwrap();
    // A code the second made, open when it is revoked; and one of the first's.
    let its_code = paired.new_code(Some(&second)).unwrap();
    let firsts_code = paired.new_code(Some(&first)).unwrap();
    let id = paired.list(Some(&second_holder))[0].id.clone();
    assert_eq!(paired.revoke(&id, Some(&first_holder)), Ok(false));
    assert_eq!(paired.holder(Some(&second)), None);
    assert!(!paired.still_paired(&second_holder));
    assert!(paired.still_paired(&first_holder));
    assert_eq!(
        paired.new_code(Some(&second)).unwrap_err(),
        Refusal::NotPaired
    );
    assert_eq!(
        paired.pair(Some(&its_code.code), None).unwrap_err(),
        Refusal::WrongCode
    );
    // The other browser's code still pairs.
    paired.pair(Some(&firsts_code.code), None).unwrap();
    // Gone is gone.
    assert_eq!(
        paired.revoke(&id, Some(&first_holder)),
        Err(Refusal::UnknownBrowser)
    );
    assert_eq!(paired.revoke("", None), Err(Refusal::UnknownBrowser));
}

#[test]
fn a_browser_may_revoke_itself_but_the_last_one_stays() {
    let paired = PairedBrowsers::in_memory(clock());
    let first = paired.pair(None, None).unwrap();
    let second = pair_another(&paired, &first, None);
    let holder = paired.holder(Some(&second)).unwrap();
    let own = paired.list(Some(&holder))[0].id.clone();
    assert_eq!(paired.revoke(&own, Some(&holder)), Ok(true));
    // One left: it cannot go, so no browser can ever pair again without a code.
    let last = paired.holder(Some(&first)).unwrap();
    let id = paired.list(None)[0].id.clone();
    assert_eq!(paired.revoke(&id, Some(&last)), Err(Refusal::LastBrowser));
    assert!(paired.still_paired(&last));
    assert!(!paired.none_paired());
    assert_eq!(paired.pair(None, None).unwrap_err(), Refusal::AlreadyPaired);
}

#[test]
fn a_revocation_survives_a_restart_and_one_not_written_still_holds_in_memory() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("browsers.json");
    let (paired, _) = PairedBrowsers::open(path.clone(), clock());
    let first = paired.pair(None, None).unwrap();
    let second = pair_another(&paired, &first, None);
    let third = pair_another(&paired, &first, None);
    let id_of = |secret: &BrowserSecret| {
        let holder = paired.holder(Some(secret)).unwrap();
        paired.list(Some(&holder))[0].id.clone()
    };
    paired.revoke(&id_of(&second), None).unwrap();
    let (again, loaded) = PairedBrowsers::open(path.clone(), clock());
    assert_eq!(loaded, BrowsersLoaded::Read { browsers: 2 });
    assert_eq!(again.holder(Some(&second)), None);
    assert!(again.holder(Some(&third)).is_some());

    // The file cannot be written any more: the revocation holds anyway, and
    // the caller is told it is not on disk.
    let third_id = id_of(&third);
    std::fs::remove_file(&path).unwrap();
    std::fs::create_dir(&path).unwrap();
    assert_eq!(paired.revoke(&third_id, None), Err(Refusal::NotSaved));
    assert_eq!(paired.holder(Some(&third)), None);
    assert_eq!(paired.flush(), Err(Refusal::NotSaved));
    // Once it can be written, flush catches up.
    std::fs::remove_dir(&path).unwrap();
    paired.flush().unwrap();
    let (restarted, _) = PairedBrowsers::open(path, clock());
    assert_eq!(restarted.holder(Some(&third)), None);
    assert!(restarted.holder(Some(&first)).is_some());
}

#[test]
fn a_file_written_before_browsers_were_described_still_loads() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("browsers.json");
    // 32 bytes each, as base64url: the last character holds no stray bits.
    let (a, b) = ("A".repeat(43), format!("{}A", "B".repeat(42)));
    std::fs::write(
        &path,
        format!(
            r#"{{"browsers": [{{"id": "old", "hash": "{a}", "paired_at": 1}},
                {{"id": "older", "hash": "{b}", "paired_at": 2}}]}}"#
        ),
    )
    .unwrap();
    let (paired, loaded) = PairedBrowsers::open(path.clone(), clock());
    assert_eq!(loaded, BrowsersLoaded::Read { browsers: 2 });
    assert_eq!(
        paired.list(None)[0],
        PairedBrowserInfo {
            id: "old".to_owned(),
            paired_at: 1,
            paired_with: None,
            user_agent: None,
            last_seen: None,
            current: false,
        }
    );
    // Written back after a revocation: the entry left is as it was, with no
    // field it never had.
    paired.revoke("older", None).unwrap();
    let text = std::fs::read_to_string(&path).unwrap();
    assert!(text.contains(&a) && !text.contains(&b), "{text}");
    assert!(
        !text.contains("null") && !text.contains("last_seen"),
        "{text}"
    );
    let (again, loaded) = PairedBrowsers::open(path, clock());
    assert_eq!(loaded, BrowsersLoaded::Read { browsers: 1 });
    assert_eq!(again.list(None)[0].id, "old");
}

#[test]
fn the_cookie_of_a_revoked_browser_is_cleared_with_the_same_attributes() {
    let set = forged('A', 'K').set_cookie();
    let clear = BrowserSecret::clear_cookie();
    assert!(clear.starts_with("calin_browser=;"), "{clear}");
    assert!(clear.contains("Max-Age=0"), "{clear}");
    for attribute in ["Path=/api", "HttpOnly", "SameSite=Strict"] {
        assert!(
            set.contains(attribute) && clear.contains(attribute),
            "{attribute}"
        );
    }
}

#[test]
fn a_code_asked_while_its_browser_is_revoked_never_outlives_the_revocation() {
    // Security review: the holder was looked up under one lock and the code
    // pushed under another, so a revocation in between left a live code.
    for _ in 0..300 {
        let paired = Arc::new(PairedBrowsers::in_memory(clock()));
        let first = paired.pair(None, None).unwrap();
        let second = pair_another(&paired, &first, None);
        let holder = paired.holder(Some(&second)).unwrap();
        let id = paired.list(Some(&holder))[0].id.clone();
        let issued = Arc::new(std::sync::atomic::AtomicUsize::new(0));
        let asking = {
            let (paired, issued) = (paired.clone(), issued.clone());
            std::thread::spawn(move || {
                while paired.new_code(Some(&second)).is_ok() {
                    issued.fetch_add(1, std::sync::atomic::Ordering::SeqCst);
                }
            })
        };
        // Revoked while the other thread is asking for codes, not before it starts.
        while issued.load(std::sync::atomic::Ordering::SeqCst) < 3 {
            std::thread::yield_now();
        }
        paired.revoke(&id, None).unwrap();
        asking.join().unwrap();
        assert!(
            lock(&paired.state)
                .codes
                .iter()
                .all(|open| open.holder != holder),
            "a revoked browser kept a pairing code"
        );
    }
}
