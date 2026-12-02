import { useEffect } from 'react';

// Closes the calling dialog/modal on Escape - the default every dialog or modal in this
// app should have (see CLAUDE.md/AGENTS.md), not something to opt into per component.
const useEscapeKey = (handler: () => void) => {
    useEffect(() => {
        const listener = (event: KeyboardEvent) => {
            if (event.key === 'Escape') {
                handler();
            }
        };

        document.addEventListener('keydown', listener);
        return () => {
            document.removeEventListener('keydown', listener);
        };
    }, [handler]);
};

export default useEscapeKey;
