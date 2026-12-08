use std::fs;
use std::path::Path;

use calin_proto::{CatalogEntry, CatalogKind, CatalogSource};

use super::*;

fn put(path: impl AsRef<Path>, text: &str) {
    let path = path.as_ref();
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, text).unwrap();
}

fn agent(dir: &Path, file: &str, body: &str) {
    put(dir.join("agents").join(file), body);
}

fn roots(claude: &tempfile::TempDir, home: Option<&tempfile::TempDir>) -> Roots {
    Roots {
        claude_dir: Some(claude.path().to_owned()),
        home_repo: home.map(|dir| dir.path().to_owned()),
    }
}

/// The absolute, link-free path an entry reports for a file of `dir`.
fn at(dir: &tempfile::TempDir, file: &str) -> Option<String> {
    let path = dir.path().join(file).canonicalize().unwrap();
    Some(path.to_str().unwrap().to_owned())
}

fn names(entries: &[CatalogEntry], kind: CatalogKind) -> Vec<&str> {
    entries
        .iter()
        .filter(|entry| entry.kind == kind)
        .map(|entry| entry.name.as_str())
        .collect()
}

#[test]
fn agents_skills_and_commands_are_read_by_front_matter() {
    let claude = tempfile::tempdir().unwrap();
    agent(
        claude.path(),
        "reviewer.md",
        "---\nname: reviewer\ndescription: Reads a diff.\ntools: Bash\n---\nBody that is ignored.\n",
    );
    put(
        claude.path().join("skills/archify/SKILL.md"),
        "---\nname: archify\ndescription: >\n  Draws\n  diagrams.\n---\n# Archify\n",
    );
    put(
        claude.path().join("commands/ship.md"),
        "---\ndescription: Ship it\n---\nShip $ARGUMENTS\n",
    );
    put(claude.path().join("commands/plain.md"), "Just a prompt.\n");

    let entries = read(&roots(&claude, None));

    assert_eq!(
        entries,
        [
            CatalogEntry {
                kind: CatalogKind::Agent,
                name: "reviewer".into(),
                description: "Reads a diff.".into(),
                source: CatalogSource::User,
                path: at(&claude, "agents/reviewer.md"),
            },
            CatalogEntry {
                kind: CatalogKind::Skill,
                name: "archify".into(),
                description: "Draws diagrams.".into(),
                source: CatalogSource::User,
                path: at(&claude, "skills/archify/SKILL.md"),
            },
            CatalogEntry {
                kind: CatalogKind::Command,
                name: "plain".into(),
                description: String::new(),
                source: CatalogSource::User,
                path: at(&claude, "commands/plain.md"),
            },
            CatalogEntry {
                kind: CatalogKind::Command,
                name: "ship".into(),
                description: "Ship it".into(),
                source: CatalogSource::User,
                path: at(&claude, "commands/ship.md"),
            },
        ]
    );
}

#[test]
fn a_project_entry_hides_a_user_entry_of_the_same_name() {
    let claude = tempfile::tempdir().unwrap();
    let home = tempfile::tempdir().unwrap();
    agent(
        claude.path(),
        "coder.md",
        "---\nname: coder\ndescription: User one\n---\n",
    );
    agent(
        &home.path().join(".claude"),
        "coder.md",
        "---\nname: coder\ndescription: Project one\n---\n",
    );

    let entries = read(&roots(&claude, Some(&home)));

    assert_eq!(entries.len(), 1);
    assert_eq!(entries[0].description, "Project one");
    assert_eq!(entries[0].source, CatalogSource::Project);
}

#[test]
fn malformed_files_are_left_out_and_never_fail_the_listing() {
    let claude = tempfile::tempdir().unwrap();
    let dir = claude.path();
    agent(dir, "good.md", "---\nname: good\ndescription: ok\n---\n");
    agent(dir, "no-front-matter.md", "Just text.\n");
    agent(
        dir,
        "unclosed.md",
        "---\nname: unclosed\ndescription: never closed\n",
    );
    agent(dir, "broken-yaml.md", "---\nname: [broken\n---\n");
    agent(dir, "no-name.md", "---\ndescription: nameless\n---\n");
    agent(
        dir,
        "bad-name.md",
        "---\nname: \"--dangerous\"\ndescription: x\n---\n",
    );
    agent(
        dir,
        "spaces.md",
        "---\nname: has space\ndescription: x\n---\n",
    );
    agent(dir, "not-markdown.txt", "---\nname: text\n---\n");
    fs::write(dir.join("agents/binary.md"), [0xff, 0xfe, 0x00, 0x01, 0x02]).unwrap();
    put(
        dir.join("skills/broken/SKILL.md"),
        "---\n: : :\n  - [\n---\n",
    );
    put(dir.join("skills/empty/SKILL.md"), "");
    // A command keeps its name when its front matter is broken.
    put(
        dir.join("commands/odd.md"),
        "---\nname: [broken\n---\nBody\n",
    );

    let entries = read(&roots(&claude, None));

    assert_eq!(names(&entries, CatalogKind::Agent), ["good"]);
    assert!(names(&entries, CatalogKind::Skill).is_empty());
    assert_eq!(names(&entries, CatalogKind::Command), ["odd"]);
    assert_eq!(entries.last().unwrap().description, "");
}

#[test]
fn a_file_larger_than_the_head_limit_is_left_out_unless_its_front_matter_fits() {
    let claude = tempfile::tempdir().unwrap();
    let filler = "x".repeat(MAX_HEAD_BYTES as usize * 2);
    agent(
        claude.path(),
        "fits.md",
        &format!("---\nname: fits\ndescription: small head\n---\n{filler}"),
    );
    agent(
        claude.path(),
        "huge.md",
        &format!("---\nname: huge\ndescription: {filler}\n---\n"),
    );

    let entries = read(&roots(&claude, None));

    assert_eq!(names(&entries, CatalogKind::Agent), ["fits"]);
}

#[test]
fn a_long_description_is_cut_to_one_line() {
    let claude = tempfile::tempdir().unwrap();
    let long = "word ".repeat(1000);
    agent(
        claude.path(),
        "talker.md",
        &format!("---\nname: talker\ndescription: |\n  {long}\n  second line\n---\n"),
    );

    let entries = read(&roots(&claude, None));

    assert_eq!(
        entries[0].description.chars().count(),
        MAX_DESCRIPTION_CHARS
    );
    assert!(!entries[0].description.contains('\n'));
}

#[test]
fn a_yaml_alias_bomb_costs_nothing() {
    let claude = tempfile::tempdir().unwrap();
    let mut yaml = String::from("---\nname: bomb\na: &a [x, x, x, x, x, x, x, x, x]\n");
    for (at, previous) in ('b'..='l').zip('a'..) {
        let refs = format!("*{previous}, ").repeat(9);
        yaml.push_str(&format!("{at}: &{at} [{refs}]\n"));
    }
    yaml.push_str("---\n");
    agent(claude.path(), "bomb.md", &yaml);
    agent(claude.path(), "fine.md", "---\nname: fine\n---\n");

    let entries = read(&roots(&claude, None));

    assert!(names(&entries, CatalogKind::Agent).contains(&"fine"));
}

#[test]
fn a_missing_folder_gives_an_empty_list() {
    assert!(read(&Roots::default()).is_empty());
    let claude = tempfile::tempdir().unwrap();
    assert!(read(&roots(&claude, None)).is_empty());
}

#[cfg(unix)]
#[test]
fn a_link_is_followed_only_into_a_known_folder() {
    use std::os::unix::fs::symlink;
    let claude = tempfile::tempdir().unwrap();
    let home = tempfile::tempdir().unwrap();
    let elsewhere = tempfile::tempdir().unwrap();
    put(
        home.path().join("agents/linked.md"),
        "---\nname: linked\ndescription: In the home repo\n---\n",
    );
    put(
        elsewhere.path().join("outside.md"),
        "---\nname: outside\ndescription: Not a known folder\n---\n",
    );
    put(
        elsewhere.path().join("skill/SKILL.md"),
        "---\nname: outside-skill\n---\n",
    );
    fs::create_dir_all(claude.path().join("agents")).unwrap();
    fs::create_dir_all(claude.path().join("skills")).unwrap();
    symlink(
        home.path().join("agents/linked.md"),
        claude.path().join("agents/linked.md"),
    )
    .unwrap();
    symlink(
        elsewhere.path().join("outside.md"),
        claude.path().join("agents/outside.md"),
    )
    .unwrap();
    symlink(
        elsewhere.path().join("skill"),
        claude.path().join("skills/outside-skill"),
    )
    .unwrap();
    // A link to a file that is not there at all.
    symlink(
        claude.path().join("gone.md"),
        claude.path().join("agents/dangling.md"),
    )
    .unwrap();

    let entries = read(&roots(&claude, Some(&home)));

    assert_eq!(names(&entries, CatalogKind::Agent), ["linked"]);
    assert!(names(&entries, CatalogKind::Skill).is_empty());
}

fn plugin_file(claude: &Path, installs: &str) {
    put(
        claude.join("plugins/installed_plugins.json"),
        &format!(r#"{{"version":2,"plugins":{{{installs}}}}}"#),
    );
}

#[test]
fn a_plugin_inside_the_plugins_folder_is_listed_under_its_name() {
    let claude = tempfile::tempdir().unwrap();
    let install = claude.path().join("plugins/cache/market/tools/1.0");
    put(
        install.join("skills/brainstorm/SKILL.md"),
        "---\nname: brainstorm\ndescription: Think first\n---\n",
    );
    put(
        install.join("commands/go.md"),
        "---\ndescription: Go\n---\n",
    );
    plugin_file(
        claude.path(),
        &format!(
            r#""tools@market":[{{"installPath":{:?}}}]"#,
            install.to_str().unwrap()
        ),
    );

    let entries = read(&roots(&claude, None));

    assert_eq!(names(&entries, CatalogKind::Skill), ["tools:brainstorm"]);
    assert_eq!(names(&entries, CatalogKind::Command), ["tools:go"]);
    assert!(
        entries
            .iter()
            .all(|entry| entry.source == CatalogSource::Plugin)
    );
}

#[test]
fn a_plugin_outside_the_plugins_folder_or_with_a_bad_name_is_ignored() {
    let claude = tempfile::tempdir().unwrap();
    let elsewhere = tempfile::tempdir().unwrap();
    put(
        elsewhere.path().join("agents/sneaky.md"),
        "---\nname: sneaky\n---\n",
    );
    let inside = claude.path().join("plugins/cache/p");
    put(inside.join("agents/inside.md"), "---\nname: inside\n---\n");
    plugin_file(
        claude.path(),
        &format!(
            r#""out@m":[{{"installPath":{:?}}}],"bad name@m":[{{"installPath":{:?}}}],"x@m":[{{"installPath":"../../../../etc"}}]"#,
            elsewhere.path().to_str().unwrap(),
            inside.to_str().unwrap(),
        ),
    );

    assert!(read(&roots(&claude, None)).is_empty());
}

#[test]
fn an_unreadable_plugin_list_is_ignored() {
    let claude = tempfile::tempdir().unwrap();
    put(
        claude.path().join("plugins/installed_plugins.json"),
        "{ not json",
    );
    agent(claude.path(), "kept.md", "---\nname: kept\n---\n");

    let entries = read(&roots(&claude, None));

    assert_eq!(names(&entries, CatalogKind::Agent), ["kept"]);
}

#[test]
fn the_configuration_folder_is_the_variable_else_dot_claude() {
    let home = Some(PathBuf::from("/home/me"));
    assert_eq!(
        claude_dir_from(Some("/custom".into()), home.clone()),
        Some(PathBuf::from("/custom"))
    );
    assert_eq!(
        claude_dir_from(Some("".into()), home.clone()),
        Some(PathBuf::from("/home/me/.claude"))
    );
    assert_eq!(
        claude_dir_from(None, home),
        Some(PathBuf::from("/home/me/.claude"))
    );
    assert_eq!(claude_dir_from(None, None), None);
}

#[test]
fn agent_names_that_could_read_as_options_are_refused() {
    for good in ["reviewer", "plugin:agent", "a.b_c-d", "x"] {
        assert!(check_name(good).is_ok(), "{good}");
    }
    for bad in ["", "-x", ".x", "a b", "a/b", "a\nb", &"x".repeat(101)] {
        assert!(check_name(bad).is_err(), "{bad:?}");
    }
}

fn file_of(roots: &Roots, kind: CatalogKind, name: &str) -> Result<CatalogFile> {
    read_file(roots, kind, name, CatalogSource::User)
}

#[test]
fn the_whole_file_of_an_agent_a_skill_and_a_command_is_read() {
    let claude = tempfile::tempdir().unwrap();
    let agent_text = "---\nname: reviewer\ndescription: Reads a diff.\n---\nBody.\n";
    let skill_text = "---\nname: archify\n---\n# Archify\n";
    let command_text = "Just a prompt.\n";
    agent(claude.path(), "reviewer.md", agent_text);
    put(claude.path().join("skills/archify/SKILL.md"), skill_text);
    put(claude.path().join("commands/plain.md"), command_text);
    let roots = roots(&claude, None);

    for (kind, name, text) in [
        (CatalogKind::Agent, "reviewer", agent_text),
        (CatalogKind::Skill, "archify", skill_text),
        (CatalogKind::Command, "plain", command_text),
    ] {
        let file = file_of(&roots, kind, name).unwrap();
        assert_eq!(
            (file.text.as_str(), file.truncated),
            (text, false),
            "{name}"
        );
    }
}

#[test]
fn an_entry_the_catalog_does_not_list_is_missing() {
    let claude = tempfile::tempdir().unwrap();
    let home = tempfile::tempdir().unwrap();
    agent(claude.path(), "coder.md", "---\nname: coder\n---\nUser.\n");
    agent(
        &home.path().join(".claude"),
        "coder.md",
        "---\nname: coder\n---\nProject.\n",
    );
    let roots = roots(&claude, Some(&home));

    for (kind, name, source) in [
        (CatalogKind::Agent, "nobody", CatalogSource::User),
        // The kind is part of the identity.
        (CatalogKind::Skill, "coder", CatalogSource::Project),
        // The project entry hides the user entry: only the listed one reads.
        (CatalogKind::Agent, "coder", CatalogSource::User),
    ] {
        let err = read_file(&roots, kind, name, source).unwrap_err();
        assert!(matches!(err, Error::Missing(_)), "{name}: {err:?}");
    }
    let listed = read_file(&roots, CatalogKind::Agent, "coder", CatalogSource::Project).unwrap();
    assert!(listed.text.ends_with("Project.\n"));
}

#[test]
fn a_name_that_is_not_a_name_is_refused_before_any_lookup() {
    let claude = tempfile::tempdir().unwrap();
    agent(claude.path(), "x.md", "---\nname: x\n---\n");
    put(claude.path().join("secret.md"), "secret");
    let roots = roots(&claude, None);

    for bad in ["../secret", "a/b", "..", "x\0y", "", "-x"] {
        let err = file_of(&roots, CatalogKind::Agent, bad).unwrap_err();
        assert!(matches!(err, Error::Invalid(_)), "{bad:?}: {err:?}");
    }
}

#[cfg(unix)]
#[test]
fn a_link_that_leaves_the_known_folders_is_not_read() {
    use std::os::unix::fs::symlink;
    let claude = tempfile::tempdir().unwrap();
    let elsewhere = tempfile::tempdir().unwrap();
    put(
        elsewhere.path().join("outside.md"),
        "---\nname: outside\n---\nPrivate.\n",
    );
    fs::create_dir_all(claude.path().join("agents")).unwrap();
    symlink(
        elsewhere.path().join("outside.md"),
        claude.path().join("agents/outside.md"),
    )
    .unwrap();

    let err = file_of(&roots(&claude, None), CatalogKind::Agent, "outside").unwrap_err();

    assert!(matches!(err, Error::Missing(_)), "{err:?}");
}

#[test]
fn a_file_over_the_cap_is_cut_and_says_so() {
    let claude = tempfile::tempdir().unwrap();
    // A file of `name` that is `MAX_FILE_BYTES - short` bytes before `tail`.
    let sized = |name: &str, short: usize, tail: &str| {
        let head = format!("---\nname: {name}\n---\n");
        let fill = MAX_FILE_BYTES as usize - head.len() - short;
        agent(
            claude.path(),
            &format!("{name}.md"),
            &format!("{head}{}{tail}", "x".repeat(fill)),
        );
    };
    sized("big", 0, "");
    sized("bigger", 0, "tail");
    // A two-byte character that straddles the cap.
    sized("split", 1, "é");
    let roots = roots(&claude, None);

    let at_cap = file_of(&roots, CatalogKind::Agent, "big").unwrap();
    assert_eq!(
        (at_cap.text.len() as u64, at_cap.truncated),
        (MAX_FILE_BYTES, false)
    );
    let over = file_of(&roots, CatalogKind::Agent, "bigger").unwrap();
    assert_eq!(
        (over.text.len() as u64, over.truncated),
        (MAX_FILE_BYTES, true)
    );
    assert!(!over.text.ends_with("tail"));
    let cut = file_of(&roots, CatalogKind::Agent, "split").unwrap();
    assert!(cut.truncated);
    assert_eq!(cut.text.len() as u64, MAX_FILE_BYTES - 1);
}

#[test]
fn a_file_that_is_not_text_is_refused() {
    let claude = tempfile::tempdir().unwrap();
    let mut bytes = b"---\nname: odd\n---\n".to_vec();
    bytes.extend([0xff, 0xfe, 0x00]);
    fs::create_dir_all(claude.path().join("agents")).unwrap();
    fs::write(claude.path().join("agents/odd.md"), bytes).unwrap();

    let err = file_of(&roots(&claude, None), CatalogKind::Agent, "odd").unwrap_err();

    assert!(
        matches!(&err, Error::Invalid(text) if text.contains("not text")),
        "{err:?}"
    );
}
