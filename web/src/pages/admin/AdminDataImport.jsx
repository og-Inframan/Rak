import BringYourData from '../project/BringYourData.jsx';

// Bring your data, done by RAK's support for a customer who sent their files
// (the api's internal/dataimport): the customer's card, on the admin console's
// routes, so every upload, start and undo is on the audit log.
export default function AdminDataImport({ projectId }) {
  return <BringYourData key={projectId} projectId={projectId} admin />;
}
