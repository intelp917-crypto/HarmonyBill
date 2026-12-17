use rusqlite::{params, Connection};
use std::time::{SystemTime, UNIX_EPOCH};

use crate::app::App;
use crate::util::{bad_req, errf, null_id, round2, AResult};

#[derive(Clone)]
pub struct JLine {
    pub account_id: i64,
    pub debit: f64,
    pub credit: f64,
    pub description: String,
}

impl JLine {
    pub fn new(account_id: i64, debit: f64, credit: f64, description: impl Into<String>) -> JLine {
        JLine { account_id, debit, credit, description: description.into() }
    }
}

pub fn now_unix() -> i64 {
    SystemTime::now().duration_since(UNIX_EPOCH).map(|d| d.as_secs() as i64).unwrap_or(0)
}

/// Writes a balanced journal entry inside tx. Zero lines are skipped.
pub fn post_journal(
    app: &App,
    tx: &Connection,
    date: &str,
    desc: &str,
    ref_type: &str,
    ref_id: i64,
    source: &str,
    user_id: i64,
    lines: &[JLine],
) -> AResult<i64> {
    let mut clean: Vec<JLine> = Vec::new();
    let mut sum_d = 0.0;
    let mut sum_c = 0.0;
    for l in lines {
        let d = round2(l.debit);
        let c = round2(l.credit);
        if d == 0.0 && c == 0.0 {
            continue;
        }
        if d < 0.0 || c < 0.0 {
            return Err(bad_req("مبلغ بدهکار یا بستانکار نمی‌تواند منفی باشد"));
        }
        clean.push(JLine { account_id: l.account_id, debit: d, credit: c, description: l.description.clone() });
        sum_d += d;
        sum_c += c;
    }
    if clean.is_empty() {
        return Ok(0);
    }
    if (sum_d - sum_c).abs() > 0.01 {
        return Err(errf(400, "UNBALANCED", "سند تراز نیست: جمع بدهکار و بستانکار برابر نیست"));
    }
    let number = app.next_counter(tx, "journal")?;
    let now = now_unix();
    tx.execute(
        "INSERT INTO journal_entries(number,date,description,ref_type,ref_id,source,created_by,created_at) VALUES(?,?,?,?,?,?,?,?)",
        params![number, date, desc, ref_type, null_id(ref_id), source, null_id(user_id), now],
    )?;
    let entry_id = tx.last_insert_rowid();
    for l in &clean {
        tx.execute(
            "INSERT INTO journal_lines(entry_id,account_id,debit,credit,description) VALUES(?,?,?,?,?)",
            params![entry_id, l.account_id, l.debit, l.credit, l.description],
        )?;
    }
    Ok(entry_id)
}

/// Writes a reversing entry for all lines of an existing journal entry (found by ref).
pub fn post_reverse(
    app: &App,
    tx: &Connection,
    ref_type: &str,
    ref_id: i64,
    date: &str,
    desc: &str,
    source: &str,
    user_id: i64,
) -> AResult<()> {
    let mut stmt = tx.prepare(
        "SELECT l.account_id, l.debit, l.credit, COALESCE(l.description,'') FROM journal_lines l JOIN journal_entries e ON e.id=l.entry_id WHERE e.ref_type=? AND e.ref_id=? ORDER BY l.id",
    )?;
    let rows = stmt.query_map(params![ref_type, ref_id], |r| {
        Ok(JLine { account_id: r.get(0)?, debit: r.get(1)?, credit: r.get(2)?, description: r.get(3)? })
    })?;
    let mut lines: Vec<JLine> = Vec::new();
    for row in rows {
        let l = row?;
        lines.push(JLine { account_id: l.account_id, debit: l.credit, credit: l.debit, description: l.description });
    }
    drop(stmt);
    if lines.is_empty() {
        return Ok(());
    }
    post_journal(app, tx, date, desc, source, ref_id, source, user_id, &lines)?;
    Ok(())
}

/// Inserts a party ledger row. For customers debit increases their debt; for suppliers credit increases our payable.
pub fn add_party_ledger(
    tx: &Connection,
    party_type: &str,
    party_id: i64,
    date: &str,
    ref_type: &str,
    ref_id: i64,
    debit: f64,
    credit: f64,
    desc: &str,
) -> AResult<()> {
    tx.execute(
        "INSERT INTO party_ledger(party_type,party_id,date,ref_type,ref_id,debit,credit,description,created_at) VALUES(?,?,?,?,?,?,?,?,?)",
        params![party_type, party_id, date, ref_type, null_id(ref_id), round2(debit), round2(credit), desc, now_unix()],
    )?;
    Ok(())
}
