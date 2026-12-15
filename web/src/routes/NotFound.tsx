import { Link } from "@tanstack/react-router";
import { PageHeader } from "../components/Page";

export function NotFoundPage() {
  return (
    <>
      <PageHeader title="Page not found">This address is not a page of the EvidenceMesh app.</PageHeader>
      <Link to="/">Go to the overview</Link>
    </>
  );
}
