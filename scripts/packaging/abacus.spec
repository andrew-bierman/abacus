# The archive already contains the final, stripped executable.
%global __os_install_post %{nil}
%global debug_package %{nil}
%global _build_id_links none

Name:           abacus
Version:        %{abacus_version}
Release:        1
Summary:        Unified command-line interface for agent workspace tools
License:        GPL-3.0-or-later
URL:            https://github.com/andrew-bierman/abacus
AutoReqProv:    no

%description
Abacus is a unified command-line interface for agent workspace tools.

%install
mkdir -p "%{buildroot}"
cp -a "%{_sourcedir}/payload/." "%{buildroot}/"

%files
%defattr(-,root,root,-)
%{_bindir}/abacus
%license %{_datadir}/licenses/abacus
