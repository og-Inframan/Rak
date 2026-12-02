// RAK Kit in the frontend: sign-in with Google or a phone, image uploads, and
// who is signed in. Use these for every sign-in and upload, and build none of
// your own; they call the backend's rakkit routes under /api.
//
//   import { GoogleButton, PhoneSignIn, ImageUpload, useUser } from './rak';
//
// Each says how to use it at its top. They take their colours and fonts from
// theme.css's custom properties, and their words from i18n/words.js's kit.*
// rows, in the language the person chose.

export { GoogleButton } from './GoogleButton.jsx';
export { PhoneSignIn } from './PhoneSignIn.jsx';
export { ImageUpload } from './ImageUpload.jsx';
export { useUser, refreshUser, setUser, signOut } from './useUser.js';
