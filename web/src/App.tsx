import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import { logout } from './api';
import { Grid, isMinimalPath } from './components/Grid';
import { Login } from './components/Login';
import { PublicView, isPublicPath } from './components/PublicView';
import { Settings } from './components/Settings';
import { Setup } from './components/Setup';
import { UpdateBar } from './components/UpdateBar';
import { SETTINGS_HASH, camFromHash, camHash, isSettingsHash } from './nav';

// History entries we push when a tile opens full screen: closing pops it, so
// the browser's back button and our own back/Esc agree.
const FULL = { cctv: 'full' };
const SETTINGS = { cctv: 'settings' };
const pushed = (s: { cctv: string }) => (history.state as { cctv?: string } | null)?.cctv === s.cctv;
const pushedFull = () => pushed(FULL);

// /public is the public view (PublicView): no login, settings or session.
// The grid finds out whether we're signed in: its first /api/cameras call
// gets 401 without a session and switches to the login screen.
export function App() {
  return (
    <>
      <UpdateBar />
      <Routes />
    </>
  );
}

function Routes() {
  const [isPublic] = useState(() => isPublicPath(location.pathname));
  const [isMinimal] = useState(() => isMinimalPath(location.pathname));
  const [view, setView] = useState<'grid' | 'login' | 'setup'>('grid');
  const [inSettings, setInSettings] = useState(() => isSettingsHash(location.hash));
  const [camId, setCamId] = useState(() => camFromHash(location.hash));
  const [arrangeId, setArrangeId] = useState<string | null>(null); // Settings → Layouts → Edit
  const goingBack = useRef(false); // history.back() called, popstate not seen yet
  // Settings' count of camera changes waiting for Apply, and a request for
  // its leave prompt when the browser's Back tries to leave with some.
  const pendingCount = useRef(0);
  const [leaveAsk, setLeaveAsk] = useState(0);
  const settingsShown = useRef(inSettings);
  settingsShown.current = inSettings;
  const shown = useRef(camId); // camId without waiting for a re-render
  shown.current = camId;
  const signedOut = useCallback(() => setView('login'), []);
  const setupNeeded = useCallback(() => setView('setup'), []);
  const doLogout = useCallback(async () => {
    try {
      await logout();
    } catch {
      // offline: the login screen is still the right place to be
    }
    setView('login');
  }, []);

  useEffect(() => {
    const sync = () => {
      goingBack.current = false;
      setCamId(camFromHash(location.hash));
      setInSettings(isSettingsHash(location.hash));
    };
    // The browser's Back out of Settings while camera changes wait: stay and
    // ask (Apply now / Later / Cancel) as Settings' own Back does. Only
    // popstate asks: the hashchange that follows the same step must not, or
    // our own leave after "Later" would be caught again.
    const onPop = () => {
      const ours = goingBack.current; // our own close, not the browser's Back
      if (!ours && settingsShown.current && pendingCount.current > 0 && !isSettingsHash(location.hash)) {
        history.pushState(SETTINGS, '', SETTINGS_HASH);
        setLeaveAsk((n) => n + 1);
        return;
      }
      sync();
    };
    window.addEventListener('popstate', onPop);
    window.addEventListener('hashchange', sync);
    return () => {
      window.removeEventListener('popstate', onPop);
      window.removeEventListener('hashchange', sync);
    };
  }, []);

  const open = useCallback((id: string) => {
    if (shown.current === id) return; // e.g. a second Enter on the tile: one entry only
    shown.current = id;
    history.pushState(FULL, '', camHash(id));
    setCamId(id);
  }, []);
  const switchTo = useCallback((id: string) => {
    history.replaceState(history.state, '', camHash(id)); // swiping adds no history
    setCamId(id);
  }, []);
  const close = useCallback(() => {
    if (goingBack.current) return; // a second Esc must not leave the app
    if (pushedFull()) {
      goingBack.current = true;
      history.back(); // popstate brings the grid back
      return;
    }
    // opened from a link or a reload: no grid entry behind us
    history.replaceState(null, '', location.pathname + location.search);
    setCamId(null);
  }, []);

  const openSettings = useCallback(() => {
    if (!isSettingsHash(location.hash)) history.pushState(SETTINGS, '', SETTINGS_HASH);
    setInSettings(true);
  }, []);
  const closeSettings = useCallback(() => {
    if (goingBack.current) return;
    if (pushed(SETTINGS)) {
      goingBack.current = true;
      history.back(); // popstate brings the grid back
      return;
    }
    history.replaceState(null, '', location.pathname + location.search);
    setInSettings(false);
  }, []);

  if (isPublic) return <PublicView openId={camId} onOpen={open} onSwitch={switchTo} onClose={close} />;
  if (view === 'login') return <Login onDone={() => setView('grid')} onSetupNeeded={setupNeeded} />;
  if (view === 'setup') return <Setup onDone={() => setView('grid')} onAlreadySet={signedOut} />;
  if (inSettings)
    return (
      <Settings
        onBack={closeSettings}
        onEditLayout={(id) => {
          setArrangeId(id);
          closeSettings();
        }}
        onSignedOut={signedOut}
        onSetupNeeded={setupNeeded}
        onPending={(n) => {
          pendingCount.current = n;
        }}
        leaveRequest={leaveAsk}
      />
    );
  return (
    <Grid
      onSignedOut={signedOut}
      onSetupNeeded={setupNeeded}
      onSettings={openSettings}
      onLogout={doLogout}
      openId={camId}
      onOpen={open}
      onSwitch={switchTo}
      onClose={close}
      arrange={arrangeId}
      onArrangeOpened={() => setArrangeId(null)}
      mode={isMinimal ? 'minimal' : undefined}
    />
  );
}
