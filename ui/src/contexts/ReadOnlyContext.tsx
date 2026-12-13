import { createContext, useContext } from 'react';

// True when the page may be looked at but not acted on (a guest on a share
// link). It overrides the viewer's role: an owner opening a share link sees
// the same read-only page as anyone else.
export const ReadOnlyContext = createContext(false);
export const useReadOnly = () => useContext(ReadOnlyContext);
