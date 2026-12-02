// Every word the app shows, in every language it offers. app.js's LANGUAGES
// says which it offers, its default first; LANGUAGE_INFO says how each is
// written.
//
// WORDS is one table: a row a string, by its id ('orders.empty'), and a
// column a language. Every string a person reads is a row here (headings,
// buttons, labels, hints, empty states, errors, toasts, aria-labels, page
// titles), shown with t('orders.empty') (i18n/language.jsx), never typed into
// a component. A row has every language of LANGUAGES, written for the people
// who read it (Hinglish as people text it, Hindi in Devanagari), never left
// out or copied from another column: words.test.js fails until it has.
// {name} in a string is filled from t()'s second argument, the same names in
// every column: t('orders.count', { count: 3 }).
//
// Ids are dotted: what the string is on (shell, state, crash, form, account,
// or the screen's name), then what it is. Keep the rows of a screen together,
// in the order the screen shows them. A row no code uses any more is taken
// out.

// Every language an app may offer: its name in its own words, the lang
// attribute its words are written in, and the Google Font for its script
// where the app's own fonts may have none (i18n/language.jsx loads it; add
// the font to styles.css's --font-scripts too). A language the app adds gets
// a line here (gu: { name: 'ગુજરાતી', lang: 'gu', font: 'Noto Sans Gujarati' })
// and a column in every row.
export const LANGUAGE_INFO = {
  en: { name: 'English', lang: 'en' },
  hi: { name: 'हिन्दी', lang: 'hi', font: 'Noto Sans Devanagari' },
  hinglish: { name: 'Hinglish', lang: 'hi-Latn' },
};

export const WORDS = {
  // The splash as the app opens (rak/Splash.jsx).
  'splash.skip': { en: 'Skip', hi: 'छोड़ें', hinglish: 'Skip karein' },
  // The shell (components/Layout.jsx and what it holds).
  'shell.skip': { en: 'Skip to content', hi: 'सीधे सामग्री पर जाएं', hinglish: 'Seedha content par jaayein' },
  'shell.sections': { en: 'Sections', hi: 'सेक्शन', hinglish: 'Sections' },
  'shell.back': { en: 'Back', hi: 'वापस', hinglish: 'Wapas' },
  'shell.close': { en: 'Close', hi: 'बंद करें', hinglish: 'Band karein' },
  'shell.language': { en: 'Language', hi: 'भाषा', hinglish: 'Bhasha' },
  'shell.chooseLanguage': { en: 'Choose your language', hi: 'अपनी भाषा चुनें', hinglish: 'Apni bhasha chunein' },
  'shell.languageNotSaved': {
    en: 'Your language is set on this phone, but it could not be saved to your account.',
    hi: 'भाषा इस फ़ोन पर बदल गई, पर आपके खाते में सेव नहीं हो पाई।',
    hinglish: 'Bhasha is phone par badal gayi, par aapke account mein save nahi ho payi.',
  },
  'tab.home': { en: 'Home', hi: 'होम', hinglish: 'Home' },

  // Loading, empty and error states (components/States.jsx).
  'state.loading': { en: 'Loading…', hi: 'लोड हो रहा है…', hinglish: 'Load ho raha hai…' },
  'state.errorTitle': { en: 'Something went wrong.', hi: 'कुछ गड़बड़ हो गई।', hinglish: 'Kuch gadbad ho gayi.' },
  'state.errorText': {
    en: 'Please try again.',
    hi: 'कृपया फिर से कोशिश करें।',
    hinglish: 'Please phir se try karein.',
  },
  'state.retry': { en: 'Try again', hi: 'फिर से कोशिश करें', hinglish: 'Phir se try karein' },

  // A screen that failed (components/ErrorBoundary.jsx).
  'crash.title': {
    en: 'Something went wrong on this screen',
    hi: 'इस स्क्रीन में कुछ गड़बड़ हो गई',
    hinglish: 'Is screen mein kuch gadbad ho gayi',
  },
  'crash.text': {
    en: 'Try again, or go to the home page.',
    hi: 'फिर से कोशिश करें, या होम पेज पर जाएं।',
    hinglish: 'Phir se try karein, ya home page par jaayein.',
  },
  'crash.retry': { en: 'Try again', hi: 'फिर से कोशिश करें', hinglish: 'Phir se try karein' },
  'crash.home': { en: 'Go to the home page', hi: 'होम पेज पर जाएं', hinglish: 'Home page par jaayein' },
  'crash.appTitle': { en: 'The app could not open', hi: 'ऐप खुल नहीं पाया', hinglish: 'App khul nahi paya' },
  'crash.appText': {
    en: 'Check your connection, then open it again.',
    hi: 'अपना इंटरनेट देखें, फिर ऐप दोबारा खोलें।',
    hinglish: 'Apna internet check karein, phir app dobara kholein.',
  },
  'crash.reload': { en: 'Open it again', hi: 'दोबारा खोलें', hinglish: 'Dobara kholein' },

  // The API's own sentences (lib/api.js).
  'api.offline': {
    en: 'The app could not be reached. Check your connection and try again.',
    hi: 'ऐप तक पहुंच नहीं हो पाई। अपना इंटरनेट देखें और फिर से कोशिश करें।',
    hinglish: 'App tak pahunch nahi ho payi. Apna internet check karke phir se try karein.',
  },
  'api.failed': {
    en: 'Something went wrong ({status}).',
    hi: 'कुछ गड़बड़ हो गई ({status})।',
    hinglish: 'Kuch gadbad ho gayi ({status}).',
  },

  // Forms that save (components/ProfileForm.jsx, useSaveForm).
  'form.save': { en: 'Save', hi: 'सेव करें', hinglish: 'Save karein' },
  'form.saving': { en: 'Saving…', hi: 'सेव हो रहा है…', hinglish: 'Save ho raha hai…' },
  'form.saved': { en: 'Saved', hi: 'सेव हो गया', hinglish: 'Save ho gaya' },
  'form.required': { en: '{field} is needed.', hi: '{field} भरना ज़रूरी है।', hinglish: '{field} bharna zaroori hai.' },
  'form.check': {
    en: 'Check the fields marked below.',
    hi: 'नीचे बताए गए खाने ठीक करें।',
    hinglish: 'Neeche bataye gaye fields theek karein.',
  },
  'form.cancel': { en: 'Cancel', hi: 'रहने दें', hinglish: 'Rehne dein' },

  // The account screen (components/ProfileForm.jsx).
  'account.title': { en: 'Account', hi: 'खाता', hinglish: 'Account' },
  'account.details': { en: 'Your details', hi: 'आपकी जानकारी', hinglish: 'Aapki details' },
  'account.name': { en: 'Name', hi: 'नाम', hinglish: 'Naam' },
  'account.phone': { en: 'Mobile number', hi: 'मोबाइल नंबर', hinglish: 'Mobile number' },
  'account.email': { en: 'Email', hi: 'ईमेल', hinglish: 'Email' },
  'account.signOut': { en: 'Log out', hi: 'लॉग आउट', hinglish: 'Log out' },
  'account.signOutTitle': { en: 'Log out?', hi: 'लॉग आउट करें?', hinglish: 'Log out karein?' },
  'account.signOutText': {
    en: 'You can sign in again any time.',
    hi: 'आप कभी भी फिर से साइन इन कर सकते हैं।',
    hinglish: 'Aap kabhi bhi phir se sign in kar sakte hain.',
  },
  'account.signingOut': { en: 'Logging out…', hi: 'लॉग आउट हो रहा है…', hinglish: 'Log out ho raha hai…' },

  // The admin page's door, with a Go backend (components/AdminGate.jsx).
  'admin.title': { en: 'Admin', hi: 'एडमिन', hinglish: 'Admin' },
  'admin.opening': {
    en: 'Opening the admin page…',
    hi: 'एडमिन पेज खुल रहा है…',
    hinglish: 'Admin page khul raha hai…',
  },
  'admin.closed': { en: 'The admin page is closed.', hi: 'एडमिन पेज बंद है।', hinglish: 'Admin page band hai.' },
  'admin.failed': {
    en: 'The admin page could not be opened.',
    hi: 'एडमिन पेज खुल नहीं पाया।',
    hinglish: 'Admin page khul nahi paya.',
  },
  'admin.pin': { en: 'PIN', hi: 'पिन', hinglish: 'PIN' },
  'admin.checking': { en: 'Checking…', hi: 'जांच हो रही है…', hinglish: 'Check ho raha hai…' },
  'admin.open': { en: 'Open', hi: 'खोलें', hinglish: 'Kholein' },
  'admin.signInTitle': {
    en: 'Sign in to the admin page',
    hi: 'एडमिन पेज के लिए साइन इन करें',
    hinglish: 'Admin page ke liye sign in karein',
  },
  'admin.signInText': {
    en: 'Only the people on the staff can open it.',
    hi: 'इसे सिर्फ़ स्टाफ़ के लोग खोल सकते हैं।',
    hinglish: 'Ise sirf staff ke log khol sakte hain.',
  },
  'admin.orPhone': {
    en: 'or with your mobile number',
    hi: 'या अपने मोबाइल नंबर से',
    hinglish: 'ya apne mobile number se',
  },
  'admin.notStaff': {
    en: 'This account is not on the staff',
    hi: 'यह खाता स्टाफ़ में नहीं है',
    hinglish: 'Yeh account staff mein nahi hai',
  },
  'admin.signingOut': { en: 'Signing out…', hi: 'साइन आउट हो रहा है…', hinglish: 'Sign out ho raha hai…' },
  'admin.signOut': {
    en: 'Sign out and use another account',
    hi: 'साइन आउट करके दूसरा खाता इस्तेमाल करें',
    hinglish: 'Sign out karke doosra account use karein',
  },

  // RAK Kit's sign-in and uploads (src/rak/).
  'kit.offline': {
    en: "Couldn't reach the app. Check your connection and try again.",
    hi: 'ऐप तक नहीं पहुंच पाए। अपना इंटरनेट देखें और फिर से कोशिश करें।',
    hinglish: 'App tak nahi pahunch paye. Apna internet check karke phir se try karein.',
  },
  'kit.signInFirst': { en: 'Sign in first.', hi: 'पहले साइन इन करें।', hinglish: 'Pehle sign in karein.' },
  'kit.notAllowed': { en: "You can't do that here.", hi: 'आप यहां यह नहीं कर सकते।', hinglish: 'Aap yahan yeh nahi kar sakte.' },
  'kit.tooBig': { en: 'That file is too big.', hi: 'यह फ़ाइल बहुत बड़ी है।', hinglish: 'Yeh file bahut badi hai.' },
  'kit.tooMany': {
    en: 'Too many tries. Wait a little and try again.',
    hi: 'बहुत बार कोशिश हो गई। थोड़ा रुककर फिर से कोशिश करें।',
    hinglish: 'Bahut baar try ho gaya. Thoda ruk kar phir se try karein.',
  },
  'kit.failed': {
    en: 'Something went wrong. Try again in a minute.',
    hi: 'कुछ गड़बड़ हो गई। एक मिनट बाद फिर से कोशिश करें।',
    hinglish: 'Kuch gadbad ho gayi. Ek minute baad phir se try karein.',
  },
  'kit.tryAgain': { en: 'Try again.', hi: 'फिर से कोशिश करें।', hinglish: 'Phir se try karein.' },
  'kit.google.continue': { en: 'Continue with Google', hi: 'Google से जारी रखें', hinglish: 'Google se continue karein' },
  'kit.google.cancelled': {
    en: "You didn't finish signing in with Google. Try again when you're ready.",
    hi: 'Google से साइन इन पूरा नहीं हुआ। जब तैयार हों, फिर से कोशिश करें।',
    hinglish: 'Google se sign in poora nahi hua. Jab ready hon, phir se try karein.',
  },
  'kit.google.expired': {
    en: 'Signing in took too long. Try again.',
    hi: 'साइन इन में बहुत देर लगी। फिर से कोशिश करें।',
    hinglish: 'Sign in mein bahut der lagi. Phir se try karein.',
  },
  'kit.google.failed': {
    en: "Signing in with Google didn't work. Try again.",
    hi: 'Google से साइन इन नहीं हो पाया। फिर से कोशिश करें।',
    hinglish: 'Google se sign in nahi ho paya. Phir se try karein.',
  },
  'kit.google.unavailable': {
    en: "Signing in with Google isn't available right now. Try again later.",
    hi: 'Google से साइन इन अभी उपलब्ध नहीं है। थोड़ी देर बाद कोशिश करें।',
    hinglish: 'Google se sign in abhi available nahi hai. Thodi der baad try karein.',
  },
  'kit.phone.label': { en: 'Mobile number', hi: 'मोबाइल नंबर', hinglish: 'Mobile number' },
  'kit.phone.send': { en: 'Send code', hi: 'कोड भेजें', hinglish: 'Code bhejein' },
  'kit.phone.sending': { en: 'Sending…', hi: 'भेजा जा रहा है…', hinglish: 'Bheja ja raha hai…' },
  'kit.phone.sent': {
    en: 'We sent a 6-digit code to {phone}.',
    hi: 'हमने {phone} पर 6 अंकों का कोड भेजा है।',
    hinglish: 'Humne {phone} par 6-digit code bheja hai.',
  },
  'kit.phone.codeSentTo': { en: 'Code sent to {phone}', hi: '{phone} पर भेजा गया कोड', hinglish: '{phone} par bheja gaya code' },
  'kit.phone.signIn': { en: 'Sign in', hi: 'साइन इन करें', hinglish: 'Sign in karein' },
  'kit.phone.checking': { en: 'Checking…', hi: 'जांच हो रही है…', hinglish: 'Check ho raha hai…' },
  'kit.phone.sendAgain': { en: 'Send again', hi: 'फिर से भेजें', hinglish: 'Phir se bhejein' },
  'kit.phone.sendAgainIn': {
    en: 'Send again in {seconds}s',
    hi: '{seconds} सेकंड में फिर से भेजें',
    hinglish: '{seconds} second mein phir se bhejein',
  },
  'kit.phone.another': { en: 'Use another number', hi: 'दूसरा नंबर इस्तेमाल करें', hinglish: 'Doosra number use karein' },
  'kit.phone.badNumber': {
    en: 'Enter a 10-digit Indian mobile number, like 98765 43210.',
    hi: '10 अंकों का भारतीय मोबाइल नंबर डालें, जैसे 98765 43210।',
    hinglish: '10-digit Indian mobile number daalein, jaise 98765 43210.',
  },
  'kit.phone.badCode': {
    en: 'Enter the 6-digit code from the text message.',
    hi: 'मैसेज में आया 6 अंकों का कोड डालें।',
    hinglish: 'Message mein aaya 6-digit code daalein.',
  },
  'kit.phone.expired': {
    en: 'That code has expired. Send a new one.',
    hi: 'यह कोड पुराना हो गया है। नया कोड भेजें।',
    hinglish: 'Yeh code expire ho gaya hai. Naya code bhejein.',
  },
  'kit.phone.locked': {
    en: "That code isn't right, and it can't be tried again. Send a new one.",
    hi: 'यह कोड सही नहीं है, और इसे दोबारा नहीं आज़मा सकते। नया कोड भेजें।',
    hinglish: 'Yeh code sahi nahi hai, aur ise dobara try nahi kar sakte. Naya code bhejein.',
  },
  'kit.phone.wrongOne': {
    en: "That code isn't right. 1 try left.",
    hi: 'यह कोड सही नहीं है। 1 मौका बाकी है।',
    hinglish: 'Yeh code sahi nahi hai. 1 try baaki hai.',
  },
  'kit.phone.wrongMany': {
    en: "That code isn't right. {count} tries left.",
    hi: 'यह कोड सही नहीं है। {count} मौके बाकी हैं।',
    hinglish: 'Yeh code sahi nahi hai. {count} tries baaki hain.',
  },
  'kit.phone.wrong': {
    en: "That code isn't right. Check the text message and try again.",
    hi: 'यह कोड सही नहीं है। मैसेज देखकर फिर से कोशिश करें।',
    hinglish: 'Yeh code sahi nahi hai. Message check karke phir se try karein.',
  },
  'kit.image.label': { en: 'Image', hi: 'फ़ोटो', hinglish: 'Photo' },
  'kit.image.hint': {
    en: 'JPEG, PNG, WebP or GIF, up to 10 MB.',
    hi: 'JPEG, PNG, WebP या GIF, 10 MB तक।',
    hinglish: 'JPEG, PNG, WebP ya GIF, 10 MB tak.',
  },
  'kit.image.choose': { en: 'Choose an image', hi: 'फ़ोटो चुनें', hinglish: 'Photo chunein' },
  'kit.image.chooseAnother': { en: 'Choose another image', hi: 'दूसरी फ़ोटो चुनें', hinglish: 'Doosri photo chunein' },
  'kit.image.alt': { en: '{label}: the chosen image', hi: '{label}: चुनी गई फ़ोटो', hinglish: '{label}: chuni gayi photo' },
  'kit.image.preparing': { en: 'Getting ready to upload…', hi: 'अपलोड की तैयारी हो रही है…', hinglish: 'Upload ki taiyari ho rahi hai…' },
  'kit.image.uploading': { en: 'Uploading… {progress}%', hi: 'अपलोड हो रहा है… {progress}%', hinglish: 'Upload ho raha hai… {progress}%' },
  'kit.image.uploadingLabel': { en: 'Uploading {label}', hi: '{label} अपलोड हो रही है', hinglish: '{label} upload ho rahi hai' },
  'kit.image.uploaded': { en: 'Uploaded.', hi: 'अपलोड हो गया।', hinglish: 'Upload ho gaya.' },
  'kit.image.notImage': {
    en: "That file isn't an image. Choose a JPEG, PNG, WebP or GIF.",
    hi: 'यह फ़ाइल फ़ोटो नहीं है। JPEG, PNG, WebP या GIF चुनें।',
    hinglish: 'Yeh file photo nahi hai. JPEG, PNG, WebP ya GIF chunein.',
  },
  'kit.image.tooBig': {
    en: 'That image is {size}; the most it can be is {max}.',
    hi: 'यह फ़ोटो {size} की है; ज़्यादा से ज़्यादा {max} हो सकती है।',
    hinglish: 'Yeh photo {size} ki hai; zyada se zyada {max} ho sakti hai.',
  },

  // The page shown until the app is built (pages/Home.jsx).
  'home.title': { en: '{app} is on its way', hi: '{app} बन रहा है', hinglish: '{app} ban raha hai' },
  'home.heading': { en: 'Your app is on its way', hi: 'आपका ऐप बन रहा है', hinglish: 'Aapka app ban raha hai' },
  'home.text': {
    en: 'It is being built right now. This page is replaced by the app as soon as its first screens are live.',
    hi: 'यह अभी बनाया जा रहा है। जैसे ही इसकी पहली स्क्रीनें लाइव होंगी, यह पेज ऐप से बदल जाएगा।',
    hinglish: 'Yeh abhi banaya ja raha hai. Jaise hi iski pehli screens live hongi, yeh page app se badal jayega.',
  },

  // A path with no page (pages/NotFound.jsx).
  'notFound.title': { en: 'This page is not here', hi: 'यह पेज यहां नहीं है', hinglish: 'Yeh page yahan nahi hai' },
  'notFound.text': {
    en: 'The address may be mistyped, or the page has moved.',
    hi: 'पता शायद गलत लिखा है, या पेज कहीं और चला गया है।',
    hinglish: 'Address shayad galat likha hai, ya page kahin aur chala gaya hai.',
  },
  'notFound.home': { en: 'Go to the home page', hi: 'होम पेज पर जाएं', hinglish: 'Home page par jaayein' },
};
