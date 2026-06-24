// hifi-customer3.jsx — Customer Portal: (Live Video + camera Playback = DEFERRED video milestone),
// Playback transport (reference for GPS route replay), Alerts inbox + ack.
// Imported from Claude Design project 82c7646b-... via DesignSync for the Phase-9 port (reference only).
// PHASE-9 SCOPE: port CustAlerts (acknowledge inbox). Use CustPlayback's transport/timeline LOOK to
// drive a MAP ROUTE replay (NOT a video frame). CustLiveVideo is OUT OF SCOPE (video milestone).

// ============================== PLAYBACK (transport reference for GPS route replay) ==============================
function CustPlayback() {
  const [playing, setPlaying] = React.useState(false);
  const events = [['warn', 'Harsh braking', '08:42', 'Bagamoyo Rd'], ['crit', 'Forward collision warning', '09:14', 'A7 highway'], ['accent', 'Geofence exit', '10:02', 'Port zone'], ['warn', 'Overspeed 96 km/h', '11:28', 'Nyerere Rd'], ['accent', 'Stop · 12 min', '12:05', 'Ubungo']];
  return (
    <div style={{ display: 'flex', width: '100%', height: '100%' }}>
      <div style={{ flex: 1, display: 'flex', flexDirection: 'column', minWidth: 0, background: 'var(--bg)' }}>
        <div style={{ height: 56, flex: '0 0 56px', borderBottom: '1px solid var(--border)', display: 'flex', alignItems: 'center', gap: 12, padding: '0 20px', background: 'var(--surface)' }}>
          <span className="mono" style={{ fontSize: 15, fontWeight: 700, whiteSpace: 'nowrap' }}>TZ-4471</span>
          <Btn sm icon="calendar">14 Jun 2026</Btn>
          <div style={{ marginLeft: 'auto', display: 'flex', gap: 9 }}><Btn sm icon="download">Download</Btn></div>
        </div>
        <div style={{ flex: 1, padding: 20, display: 'flex', flexDirection: 'column', gap: 14, minHeight: 0 }}>
          {/* PHASE-9: this pane is the MAP with the route polyline + an animated marker, not a video tile. */}
          <div style={{ flex: 1, minHeight: 0, borderRadius: 'var(--r-lg)', overflow: 'hidden', position: 'relative' }} className="map" />
          {/* transport + timeline */}
          <div className="card" style={{ padding: 14, flex: '0 0 auto' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 14, marginBottom: 12 }}>
              <IconBtn n="chevl" sm /><button className="iconbtn" onClick={() => setPlaying((p) => !p)} style={{ width: 40, height: 40, background: 'var(--accent)', color: '#fff', borderColor: 'transparent' }}><Ico n={playing ? 'pause' : 'play'} s={18} fill="#fff" sw={0} style={{ marginLeft: playing ? 0 : 2 }} /></button><IconBtn n="chevr" sm />
              <span className="mono tnum" style={{ fontSize: 13, fontWeight: 600 }}>09:14:22 <span className="t4">/ 24:00:00</span></span>
              <div style={{ marginLeft: 'auto', display: 'flex', gap: 7 }}><Seg items={['1x', '2x', '4x']} value="1x" onChange={() => {}} /></div>
            </div>
            <div style={{ position: 'relative', height: 34, borderRadius: 8, background: 'var(--surface-3)', overflow: 'hidden' }}>
              <div style={{ position: 'absolute', left: 0, top: 0, bottom: 0, width: '38%', background: 'var(--accent-soft)' }} />
              {[['12%', 'warn'], ['38%', 'crit'], ['54%', 'accent'], ['72%', 'warn'], ['85%', 'accent']].map(([l, tone], i) => (
                <div key={i} style={{ position: 'absolute', left: l, top: 6, bottom: 6, width: 3, borderRadius: 2, background: `var(--${tone})` }} />
              ))}
              <div style={{ position: 'absolute', left: '38%', top: -2, bottom: -2, width: 2.5, background: 'var(--accent)' }}><div style={{ position: 'absolute', top: -5, left: -5, width: 13, height: 13, borderRadius: '50%', background: 'var(--accent)', border: '2px solid var(--surface)', boxShadow: 'var(--sh-sm)' }} /></div>
            </div>
            <div style={{ display: 'flex', justifyContent: 'space-between', marginTop: 7 }} className="t4 mono">
              <span>00:00</span><span>06:00</span><span>12:00</span><span>18:00</span><span>24:00</span>
            </div>
          </div>
        </div>
      </div>
      <aside style={{ width: 300, flex: '0 0 300px', background: 'var(--surface)', borderLeft: '1px solid var(--border)', display: 'flex', flexDirection: 'column' }}>
        <div style={{ padding: '15px 16px', borderBottom: '1px solid var(--border)', display: 'flex', alignItems: 'center', gap: 8 }}>
          <h2 className="h2" style={{ fontSize: 15 }}>Events</h2><Badge tone="outline">{events.length}</Badge>
          <IconBtn n="filter" sm bare style={{ marginLeft: 'auto' }} />
        </div>
        <div style={{ flex: 1, overflowY: 'auto' }}>
          {events.map((e, i) => (
            <div key={i} style={{ display: 'flex', gap: 11, padding: '13px 16px', borderBottom: '1px solid var(--border)', cursor: 'pointer', background: i === 1 ? 'var(--accent-soft)' : 'transparent' }}>
              <span style={{ width: 30, height: 30, borderRadius: 8, background: `var(--${e[0]}-soft)`, color: `var(--${e[0]})`, display: 'flex', alignItems: 'center', justifyContent: 'center', flex: '0 0 auto' }}><Ico n={e[0] === 'crit' ? 'sos' : e[0] === 'warn' ? 'alert' : 'flag'} s={14} /></span>
              <div style={{ flex: 1, minWidth: 0 }}>
                <div style={{ fontSize: 12.5, fontWeight: 700 }}>{e[1]}</div>
                <div className="t3" style={{ fontSize: 11.5 }}>{e[3]}</div>
              </div>
              <span className="t4 mono" style={{ fontSize: 11 }}>{e[2]}</span>
            </div>
          ))}
        </div>
      </aside>
    </div>
  );
}

// ============================== ALERTS + NOTIFICATIONS (PHASE-9 inbox + acknowledge) ==============================
const CALERTS = [
  ['crit', 'SOS triggered', 'TZ-4471', 'J. Mokassa', '2m ago', 'Open'],
  ['warn', 'Overspeed · 96 km/h', 'TZ-2210', 'S. Ndulu', '8m ago', 'Open'],
  ['warn', 'Harsh braking', 'TZ-8830', 'P. Kessy', '14m ago', 'Ack'],
  ['accent', 'Geofence exit', 'TZ-3391', 'A. Juma', '31m ago', 'Ack'],
  ['warn', 'Fatigue detected', 'TZ-2255', 'M. Lema', '38m ago', 'Open'],
];
const RULES = [['Overspeed', '> 90 km/h', 'warn', true], ['SOS button', 'Immediate', 'crit', true], ['Harsh braking', 'AI detection', 'warn', true], ['Geofence', 'Enter / exit zones', 'accent', true], ['Device offline', '> 30 minutes', 'crit', true], ['Idle', '> 15 minutes', 'accent', false]];
function CustAlerts() {
  const [data, setData] = React.useState(CALERTS);
  const [tab, setTab] = React.useState('All');
  const openCount = data.filter((a) => a[5] === 'Open').length;
  const list = data.filter((a) => tab === 'All' || (tab === 'Open' ? a[5] === 'Open' : a[0] === 'crit'));
  const ack = (a) => setData((d) => d.map((x) => x === a ? [x[0], x[1], x[2], x[3], x[4], 'Ack'] : x));
  // PHASE-9: ackAll iterates per-row POST /alerts/{id}/ack (NO bulk route exists — do not fabricate one).
  const ackAll = () => { setData((d) => d.map((x) => x[5] === 'Open' ? [x[0], x[1], x[2], x[3], x[4], 'Ack'] : x)); hsToast('All alerts acknowledged', { tone: 'ok' }); };
  return (
    <CustPage max={1280}>
      <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
        <h1 className="h1" style={{ fontSize: 22 }}>Alerts</h1>{openCount > 0 ? <Badge tone="crit" dot>{openCount} open</Badge> : <Badge tone="ok" dot>All clear</Badge>}
        <div style={{ marginLeft: 'auto', display: 'flex', gap: 9 }}><Btn sm icon="check" onClick={ackAll}>Acknowledge all</Btn></div>
      </div>
      <div style={{ display: 'grid', gridTemplateColumns: '1.5fr 1fr', gap: 16, alignItems: 'start' }}>
        <Card title="Alert feed" sub="Live · last 24 hours" bodyStyle={{ padding: 0 }} action={<Seg items={['All', 'Critical', 'Open']} value={tab} onChange={setTab} />}>
          {list.map((a, i) => (
            <div key={i} style={{ display: 'flex', alignItems: 'center', gap: 12, padding: '14px 17px', borderBottom: i < list.length - 1 ? '1px solid var(--border)' : 'none' }}>
              <span style={{ width: 34, height: 34, borderRadius: 9, background: `var(--${a[0]}-soft)`, color: `var(--${a[0]})`, display: 'flex', alignItems: 'center', justifyContent: 'center', flex: '0 0 auto' }}><Ico n={a[0] === 'crit' ? 'sos' : a[0] === 'warn' ? 'alert' : 'flag'} s={16} /></span>
              <div style={{ flex: 1, minWidth: 0 }}>
                <div style={{ fontSize: 13, fontWeight: 700 }}>{a[1]}</div>
                <div className="t3" style={{ fontSize: 12 }}><span className="mono">{a[2]}</span> · {a[3]}</div>
              </div>
              <span className="t4 mono" style={{ fontSize: 11 }}>{a[4]}</span>
              {a[5] === 'Open'
                ? <Btn sm kind="soft" onClick={() => { ack(a); hsToast('Alert acknowledged'); }}>Acknowledge</Btn>
                : <Badge tone="warn">Ack</Badge>}
            </div>
          ))}
        </Card>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <Card title="Notification channels" sub="Where alerts are delivered">
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              {[['Push notifications', 'Mobile app', 'phone', true], ['Email', 'ops@kibo.co.tz', 'report', true], ['SMS', '+255 744 ··· 21', 'phone', true], ['WhatsApp', 'Coming soon', 'phone', false]].map(([t, d, ic, on], i, a) => (
                <div key={t} style={{ display: 'flex', alignItems: 'center', gap: 11, padding: '11px 0', borderBottom: i < a.length - 1 ? '1px solid var(--border)' : 'none' }}>
                  <span style={{ width: 32, height: 32, borderRadius: 8, background: 'var(--surface-3)', color: 'var(--text-2)', display: 'flex', alignItems: 'center', justifyContent: 'center' }}><Ico n={ic} s={15} /></span>
                  <div style={{ flex: 1 }}><div style={{ fontSize: 13, fontWeight: 600 }}>{t}</div><div className="t3" style={{ fontSize: 11.5 }}>{d}</div></div>
                  <Toggle on={on} />
                </div>
              ))}
            </div>
          </Card>
          <Card title="Alert rules" sub="Triggers enabled for this fleet" bodyStyle={{ padding: 0 }} action={<IconBtn n="plus" sm bare />}>
            {RULES.map((r, i) => (
              <div key={r[0]} style={{ display: 'flex', alignItems: 'center', gap: 11, padding: '12px 17px', borderBottom: i < RULES.length - 1 ? '1px solid var(--border)' : 'none' }}>
                <Dot tone={r[2]} />
                <div style={{ flex: 1 }}><div style={{ fontSize: 12.5, fontWeight: 600 }}>{r[0]}</div><div className="t3" style={{ fontSize: 11 }}>{r[1]}</div></div>
                <Toggle on={r[3]} />
              </div>
            ))}
          </Card>
        </div>
      </div>
    </CustPage>
  );
}

Object.assign(window, { CustPlayback, CustAlerts });
